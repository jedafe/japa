import 'package:flutter/material.dart';
import 'package:flutter_riverpod/flutter_riverpod.dart';
import 'package:japaconnect_core/japaconnect_core.dart';
import 'package:japaconnect_mobile/features/tools/scholarships/providers/scholarships_provider.dart';
import 'package:japaconnect_mobile/i18n/app_localizations.dart';

class ScholarshipsScreen extends ConsumerWidget {
  const ScholarshipsScreen({super.key});

  @override
  Widget build(BuildContext context, WidgetRef ref) {
    final state = ref.watch(scholarshipsProvider);
    final t = ref.watch(tProvider);
    return Scaffold(
      appBar: AppBar(title: Text(t('tools.scholarships'))),
      body: state.when(
        data: (items) => ListView.builder(
          itemCount: items.length,
          itemBuilder: (_, i) {
            final isSaved = items[i].isSaved;
            return ListTile(
              title: Text(items[i].title ?? ''),
              trailing: IconButton(
                icon: Icon(
                    isSaved ? Icons.bookmark : Icons.bookmark_border),
                onPressed: () async {
                  final service = ref.read(scholarshipsServiceProvider);
                  final id = items[i].id;
                  try {
                    if (isSaved) {
                      await service.unsave(id);
                    } else {
                      await service.save(id);
                    }
                  } catch (e) {
                    if (context.mounted) {
                      ScaffoldMessenger.of(context).showSnackBar(
                        SnackBar(content: Text(t('common.error'))),
                      );
                    }
                    return;
                  }
                  // Re-fetch so the bookmark reflects the server state.
                  ref.invalidate(scholarshipsProvider);
                },
              ),
            );
          },
        ),
        loading: () => const LoadingShimmer(),
        error: (e, _) => JcErrorWidget(
          error: e,
          onRetry: () => ref.invalidate(scholarshipsProvider),
        ),
      ),
    );
  }
}
