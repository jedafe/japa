-- Polymorphic follow-target probes and counter updates. The entity_id
-- column carries no FK by design, so existence validation and counter
-- maintenance dispatch per entity type — one static query per table.

-- name: FollowableUserExists :one
SELECT EXISTS(SELECT 1 FROM users WHERE id = @id AND status = 'active');

-- name: FollowableSpaceExists :one
SELECT EXISTS(SELECT 1 FROM spaces WHERE id = @id AND deleted_at IS NULL);

-- name: FollowableTagExists :one
SELECT EXISTS(SELECT 1 FROM tags WHERE id = @id);

-- name: FollowableOrganizationExists :one
SELECT EXISTS(SELECT 1 FROM organizations WHERE id = @id AND deleted_at IS NULL);

-- name: FollowableSourceExists :one
SELECT EXISTS(SELECT 1 FROM intel_sources WHERE id = @id);

-- name: BumpUserFollowerCount :exec
UPDATE users SET follower_count = GREATEST(0, follower_count + @delta) WHERE id = @id;

-- name: BumpSpaceFollowerCount :exec
UPDATE spaces SET follower_count = GREATEST(0, follower_count + @delta) WHERE id = @id;

-- name: BumpTagFollowerCount :exec
UPDATE tags SET follower_count = GREATEST(0, follower_count + @delta) WHERE id = @id;

-- name: BumpOrganizationFollowerCount :exec
UPDATE organizations SET follower_count = GREATEST(0, follower_count + @delta) WHERE id = @id;

-- name: BumpSourceFollowerCount :exec
UPDATE intel_sources SET follower_count = GREATEST(0, follower_count + @delta) WHERE id = @id;
