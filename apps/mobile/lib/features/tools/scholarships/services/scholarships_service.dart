import 'package:japaconnect_core/japaconnect_core.dart';

class ScholarshipsService {
  final JcApiClient _client;
  ScholarshipsService(this._client);

  Future<List<Scholarship>> listScholarships() async {
    final response = await _client.get<List<Scholarship>>(
      '/scholarships',
      parse: (json) =>
          (json as List).map((e) => Scholarship.fromJson(e as Map<String, dynamic>)).toList(),
    );
    return response;
  }

  /// Canonical ids (projection + guide) of the signed-in user's saved
  /// scholarships. The finder payload carries no per-row save state, so the
  /// tracker list is the only source of truth. Returns an empty set when the
  /// request fails (e.g. signed out) — saving is optional-auth.
  Future<Set<String>> listSavedIds() async {
    try {
      final ids = await _client.get<Set<String>>(
        '/scholarships/saved?page_size=100',
        parse: (json) {
          final out = <String>{};
          final items = json is Map<String, dynamic> ? json['items'] : json;
          if (items is List) {
            for (final raw in items) {
              if (raw is! Map<String, dynamic>) continue;
              final nested = raw['scholarship'];
              if (nested is Map<String, dynamic>) {
                final pid = nested['id'];
                final gid = nested['guide_id'];
                if (pid is String && pid.isNotEmpty) out.add(pid);
                if (gid is String && gid.isNotEmpty) out.add(gid);
              }
              final sid = raw['scholarship_id'];
              final gid = raw['guide_id'];
              if (sid is String && sid.isNotEmpty) out.add(sid);
              if (gid is String && gid.isNotEmpty) out.add(gid);
            }
          }
          return out;
        },
      );
      return ids;
    } catch (_) {
      return <String>{};
    }
  }

  Future<void> save(String id) async {
    await _client.post<void>('/scholarships/$id/save', parse: (_) {});
  }

  Future<void> unsave(String id) async {
    await _client.delete('/scholarships/$id/save');
  }
}
