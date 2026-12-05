import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:japaconnect_core/japaconnect_core.dart';
import 'package:japaconnect_mobile/features/tools/scholarships/services/scholarships_service.dart';

final scholarshipsServiceProvider = Provider<ScholarshipsService>((ref) {
  final client = ref.watch(jcApiClientProvider);
  return ScholarshipsService(client);
});

/// The finder rows carry no per-row save state; merge the signed-in user's
/// tracker ids so the bookmark icon reflects reality. Mutations invalidate
/// this provider so the icon updates after save/unsave.
final scholarshipsProvider =
    FutureProvider.autoDispose<List<Scholarship>>((ref) async {
  final service = ref.watch(scholarshipsServiceProvider);
  final results = await Future.wait([
    service.listScholarships(),
    service.listSavedIds(),
  ]);
  final items = results[0] as List<Scholarship>;
  final savedIds = results[1] as Set<String>;
  if (savedIds.isEmpty) return items;
  return items
      .map((s) => savedIds.contains(s.id) ||
              (s.guideId != null && savedIds.contains(s.guideId))
          ? s.copyWith(isSaved: true)
          : s)
      .toList();
});
