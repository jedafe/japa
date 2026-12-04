package worker

import (
	"context"
	"encoding/json"
	"log/slog"

	"github.com/jackc/pgx/v5/pgtype"
)

// EnqueueProductReviewStats schedules the §14 product review rollup. The
// worker recomputes products.rating_avg/review_count from live published
// review rows; enqueue failure is logged and never blocks the content write.
func EnqueueProductReviewStats(ctx context.Context, productID pgtype.UUID) {
	if taskEnqueuer == nil || !productID.Valid {
		return
	}
	payload, err := json.Marshal(map[string]string{"product_id": productID.String()})
	if err != nil {
		slog.Warn("worker: product review stats enqueue marshal failed", "product_id", productID.String(), "error", err)
		return
	}
	if err := taskEnqueuer.Enqueue(TypeProductSyncReviewStats, payload); err != nil {
		slog.Warn("worker: product review stats enqueue failed", "product_id", productID.String(), "error", err)
	}
}
