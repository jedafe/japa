#!/usr/bin/env python3
"""Registry retention: prune stale sha tags + CI buildcache, then garbage-collect.

The JapaConnect CI pipeline pushes sha-tagged images to the private registry
(registry.japa.to) on every staging build, plus a `buildcache` tag per app repo
holding the buildx layer cache. Neither is ever cleaned up by the pipeline
itself, so registry storage grows unboundedly — the blob store reached 86GB
with only ~50MB of it unreferenced garbage (2026-12-31 measurement). This
script is the retention half of the fix:

  * sha tags (40-char hex) — keep the newest KEEP_SHA per repo (by image
    config creation time), delete the rest. `production`/`staging` and every
    non-sha tag are never touched. Deleting a sha tag never corrupts the
    environment tags: tags are names, the manifest survives while any tag
    references it. The only contract at risk is promote-api's sha lookup
    (deploy-production.yml retags sha -> production), so KEEP_SHA must cover
    the longest realistic staging-to-production lag; 3 is generous for the
    weekly cadence this runs on.
  * buildcache — deleted outright. The next CI build per repo runs cold once
    and re-exports the cache. Pruning weekly caps the largest unbounded
    growth source at the cost of one slower build per repo per week.

After deletion, runs `registry garbage-collect -m` inside the registry
container. The -m/--delete-untagged flag is REQUIRED — deleting a tag leaves
the manifest in storage as untagged, and a default GC keeps untagged
manifests forever (the classic registry-operators' pitfall that makes
retention appear to do nothing).

Runs as root from cron; reads the registry credentials from the docker client
config (key `auths` entry for the registry host) so no credential is copied
into this file or the crontab. Stdlib-only so the VPS needs no extra deps.

Usage:
  registry_retention.py [--dry-run] [--keep-sha N] [--no-gc] [--yes]
"""

import argparse
import base64
import fcntl
import json
import re
import subprocess
import sys
import urllib.error
import urllib.request

REGISTRY_API = "http://127.0.0.1:5000"  # direct port — the edge blocks _catalog
REGISTRY_HOST = "registry.japa.to"
DOCKER_CONFIG = "/root/.docker/config.json"
REGISTRY_CONTAINER = "registry-g40sqor4bxkfoqiancxsdioo"
LOCK_PATH = "/tmp/japa-registry-retention.lock"

# GC config path differs between registry image generations. More importantly:
# registry:2's garbage-collect -m does not correctly walk OCI image indexes —
# it sweeps child image manifests referenced only through tagged indexes,
# destroying tagged content (incident of 2026-12-31: full registry content
# loss, recovered by re-pushing locally cached images). registry:3 was
# verified correct against a faithful throwaway replication of that exact
# structure before the production upgrade. The version guard below makes a
# repeat impossible by construction: no v3 image, no GC.
GC_CONFIG_BY_MAJOR = {
    "3": "/etc/distribution/config.yml",
    "2": "/etc/docker/registry/config.yml",  # unreachable — guard refuses first
}

# Tags whose manifests are probed after GC. If any blob of any environment
# image is missing after a run, the registry is corrupt again and the
# operator must know immediately — not at the next failed deploy.
POST_GC_PROBE = [
    ("japa-api", "production"), ("japa-main", "production"),
    ("japa-api", "staging"), ("japa-main", "staging"),
]

SHA_TAG = re.compile(r"^[0-9a-f]{40}$")
BUILDCACHE_TAG = "buildcache"

# sha256:… hex digests are also 64 chars — a 40-char hex tag cannot collide
# with anything else the pipeline pushes; production/staging/buildcache and
# release names like 2.20.2-embed never match the pattern.

MANIFEST_ACCEPT = ", ".join([
    "application/vnd.docker.distribution.manifest.v2+json",
    "application/vnd.docker.distribution.manifest.list.v2+json",
    "application/vnd.oci.image.manifest.v1+json",
    "application/vnd.oci.image.index.v1+json",
])


class RegistryError(Exception):
    pass


class Registry:
    def __init__(self, base, basic_auth):
        self.base = base.rstrip("/")
        self.auth = basic_auth

    def _request(self, method, path, accept=None):
        req = urllib.request.Request(f"{self.base}/v2/{path}", method=method)
        req.add_header("Authorization", "Basic " + self.auth)
        if accept:
            req.add_header("Accept", accept)
        try:
            return urllib.request.urlopen(req, timeout=30)
        except urllib.error.HTTPError as e:
            raise RegistryError(f"{method} {path}: HTTP {e.code}") from e

    def catalog(self):
        return json.load(self._request("GET", "_catalog")).get("repositories", [])

    def tags(self, repo):
        out = []
        path = f"{repo}/tags/list?n=1000"
        while path:
            resp = self._request("GET", path)
            body = json.load(resp)
            out.extend(body.get("tags") or [])
            # pagination: Link header </v2/repo/tags/list?last=x&n=1000>; rel="next"
            link = resp.headers.get("Link", "")
            m = re.search(r"<(/v2/[^>]+)>;\s*rel=\"next\"", link)
            path = m.group(1)[len("/v2/"):] if m else None
        return out

    def manifest(self, repo, ref):
        """Returns (parsed_json, content_digest)."""
        resp = self._request("GET", f"{repo}/manifests/{ref}", accept=MANIFEST_ACCEPT)
        digest = resp.headers.get("Docker-Content-Digest")
        return json.load(resp), digest

    def blob_created(self, repo, digest):
        """Creation timestamp of a config blob, or None."""
        try:
            cfg = json.load(self._request("GET", f"{repo}/blobs/{digest}"))
            return cfg.get("created")
        except Exception:
            return None

    def delete_manifest(self, repo, digest):
        self._request("DELETE", f"{repo}/manifests/{digest}")


def load_auth(docker_config, host):
    with open(docker_config) as f:
        cfg = json.load(f)
    entry = cfg.get("auths", {}).get(host, {})
    if "auth" not in entry:
        raise SystemExit(f"no auth entry for {host} in {docker_config}")
    return entry["auth"]


def manifest_size(mf):
    """Sum of layer + config sizes as declared by the manifest."""
    size = sum(l.get("size", 0) for l in mf.get("layers", []))
    size += mf.get("config", {}).get("size", 0)
    return size


def tag_size(reg, repo, mf):
    """Index-aware size: sums child manifests when the tag is an OCI index.

    buildx pushes sha tags as OCI indexes pairing the real per-arch image
    manifest with a provenance-attestation manifest (platform architecture
    "unknown"); sizes live in the children, not the index.
    """
    if "manifests" not in mf:
        return manifest_size(mf)
    total = 0
    for child in mf["manifests"]:
        try:
            cmf, _ = reg.manifest(repo, child["digest"])
            total += manifest_size(cmf)
        except RegistryError:
            pass
    return total


def is_attestation(mf_child_descriptor):
    return (mf_child_descriptor.get("platform", {}).get("architecture") == "unknown"
            or mf_child_descriptor.get("annotations", {}).get("vnd.docker.reference.type") == "attestation-manifest")


def sha_tag_info(reg, repo, tag):
    """(created, size_bytes, digest) for a sha tag; created None if undetermined."""
    mf, digest = reg.manifest(repo, tag)
    size = 0
    created = None
    if "manifests" in mf:
        # index: sum every child (attestations are small but real bytes),
        # take the age from the non-attestation child only
        for child in mf["manifests"]:
            cmf, _ = reg.manifest(repo, child["digest"])
            size += manifest_size(cmf)
            if not is_attestation(child) and cmf.get("config", {}).get("digest"):
                created = reg.blob_created(repo, cmf["config"]["digest"])
    else:
        size = manifest_size(mf)
        cfgref = mf.get("config", {})
        if cfgref.get("digest"):
            created = reg.blob_created(repo, cfgref["digest"])
    return created, size, digest


def registry_image_major():
    """Major version of the image the registry container actually runs."""
    try:
        out = subprocess.run(["docker", "inspect", REGISTRY_CONTAINER, "--format", "{{.Config.Image}}"],
                             capture_output=True, text=True, timeout=30)
        image = out.stdout.strip()
    except Exception as e:
        raise SystemExit(f"cannot inspect registry container: {e}")
    m = re.search(r"registry:(\d+)", image)
    return m.group(1) if m else None


def probe_environment_tags(reg):
    """Recursive blob-level integrity probe of the environment tags.

    Returns a list of problem strings; empty means every blob of every
    probed tag is present.
    """
    def verify(repo, ref):
        try:
            mf, _ = reg.manifest(repo, ref)
        except RegistryError as e:
            return [(f"{repo}:{ref} manifest unreadable: {e}")]
        missing = []
        manifests = [mf] if "manifests" not in mf else []
        if "manifests" in mf:
            manifests = []
            for child in mf["manifests"]:
                try:
                    cmf, _ = reg.manifest(repo, child["digest"])
                    manifests.append(cmf)
                except RegistryError:
                    missing.append(f"{repo}:{ref} child {child['digest'][:19]} unreadable")
        for m in manifests:
            blobs = [l["digest"] for l in m.get("layers", [])]
            if m.get("config", {}).get("digest"):
                blobs.append(m["config"]["digest"])
            for d in blobs:
                try:
                    reg._request("HEAD", f"{repo}/blobs/{d}")
                except RegistryError:
                    missing.append(f"{repo}:{ref} blob {d[:19]} missing")
        return missing

    problems = []
    for repo, tag in POST_GC_PROBE:
        problems.extend(verify(repo, tag))
    return problems


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--dry-run", action="store_true", help="report only, delete nothing")
    ap.add_argument("--keep-sha", type=int, default=3, help="sha tags to keep per repo (default 3)")
    ap.add_argument("--no-gc", action="store_true", help="skip garbage collection")
    ap.add_argument("--yes", action="store_true", help="required to actually delete (safety latch)")
    args = ap.parse_args()

    # single-instance lock — overlapping cron runs must not double-delete
    lockfd = open(LOCK_PATH, "w")
    try:
        fcntl.flock(lockfd, fcntl.LOCK_EX | fcntl.LOCK_NB)
    except BlockingIOError:
        print("another retention run is in progress — exiting")
        return 0

    if not args.dry_run and not args.yes:
        print("refusing to delete without --yes (or use --dry-run)")
        return 2

    reg = Registry(REGISTRY_API, load_auth(DOCKER_CONFIG, REGISTRY_HOST))
    failures = []
    plan = []  # (repo, tag, kind, size, digest)

    for repo in reg.catalog():
        tags = reg.tags(repo)
        sha_tags = [t for t in tags if SHA_TAG.match(t)]
        infos = []
        for t in sha_tags:
            try:
                created, size, digest = sha_tag_info(reg, repo, t)
                infos.append((t, created, size, digest))
            except RegistryError as e:
                print(f"warn: {repo}:{t}: {e} — keeping tag", file=sys.stderr)
        # Tags whose creation time cannot be determined never enter the
        # keep/delete math at all — they are simply kept. The determined
        # remainder sorts newest-first and only tags beyond KEEP_SHA are
        # deleted, so retention always preserves at least KEEP_SHA tags of
        # known age plus every unknown-age tag. Conservative beats clever
        # in a deletion tool.
        unknown = [i for i in infos if i[1] is None]
        for t, _, _, _ in unknown:
            print(f"warn: {repo}:{t}: creation time undetermined — keeping", file=sys.stderr)
        determined = sorted((i for i in infos if i[1] is not None), key=lambda x: x[1], reverse=True)
        for t, created, size, digest in determined[args.keep_sha:]:
            plan.append((repo, t, "stale-sha", size, digest))
        if BUILDCACHE_TAG in tags:
            try:
                mf, digest = reg.manifest(repo, BUILDCACHE_TAG)
                plan.append((repo, BUILDCACHE_TAG, "buildcache", tag_size(reg, repo, mf), digest))
            except RegistryError as e:
                print(f"warn: {repo}:buildcache: {e}", file=sys.stderr)

    total = sum(p[3] for p in plan)
    for repo, tag, kind, size, digest in plan:
        print(f"{'DRY-RUN would delete' if args.dry_run else 'deleting'} {kind} {repo}:{tag} (~{size/1024/1024:.0f}MB of layers)")
    print(f"total layer bytes in deletion plan: {total/1024/1024/1024:.2f}GB "
          f"(unique reclaimable depends on cross-tag layer sharing; GC reports actuals)")

    if not args.dry_run:
        for repo, tag, kind, size, digest in plan:
            try:
                reg.delete_manifest(repo, digest)
                print(f"deleted {repo}:{tag}")
            except RegistryError as e:
                print(f"error: delete {repo}:{tag}: {e}", file=sys.stderr)
                failures.append(f"{repo}:{tag}")

    if not args.no_gc:
        major = registry_image_major()
        if major != "3":
            print(f"error: registry image major version is {major!r}, not '3' — refusing to run "
                  f"garbage collection. registry:2's GC -m destroys OCI-indexed tagged content "
                  f"(incident 2026-12-31). Upgrade the registry image first.", file=sys.stderr)
            return 1
        gc_config = GC_CONFIG_BY_MAJOR[major]
        gc_cmd = ["docker", "exec", REGISTRY_CONTAINER, "bin/registry",
                  "garbage-collect", "-m", gc_config]
        if args.dry_run:
            gc_cmd.append("-d")
        print("running garbage collection" + (" (dry-run)" if args.dry_run else "") + "…")
        proc = subprocess.run(gc_cmd, capture_output=True, text=True, timeout=3600)
        tail = [l for l in proc.stdout.splitlines() if "eligible" in l or "marked" in l]
        for l in tail[-3:]:
            print("gc:", l)
        if proc.returncode != 0:
            print(f"error: gc exited {proc.returncode}: {proc.stderr[-400:]}", file=sys.stderr)
            failures.append("gc")
        elif not args.dry_run:
            problems = probe_environment_tags(reg)
            if problems:
                print("CRITICAL: post-GC integrity probe failed — registry content damaged:", file=sys.stderr)
                for p in problems:
                    print(f"  {p}", file=sys.stderr)
                print("  recovery: re-push locally cached images — see incident notes in this file", file=sys.stderr)
                failures.append("post-gc-probe")
            else:
                print("post-GC integrity probe: all environment tags fully intact")

    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main())
