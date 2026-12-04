package worker

import "testing"

func TestPaymentWebhookTransitionProceedsDisputeLifecycle(t *testing.T) {
	tests := []struct {
		current, next, eventType string
		want                     bool
	}{
		{"succeeded", "disputed", "charge.dispute.created", true},
		{"disputed", "disputed", "charge.dispute.remind", false},
		{"disputed", "refunded", "charge.dispute.closed", true},
		{"disputed", "succeeded", "charge.dispute.closed", true},
		{"disputed", "succeeded", "charge.dispute.funds_reinstated", true},
		{"disputed", "succeeded", "charge.dispute.resolve", true},
		{"disputed", "succeeded", "charge.success", false},           // late original success is not a win
		{"disputed", "succeeded", "payment_intent.succeeded", false}, // out-of-order delivery stays disputed
		{"succeeded", "refunded", "charge.refunded", true},
		{"succeeded", "succeeded", "charge.succeeded", true},      // retry repairs durable settlement enqueue
		{"succeeded", "succeeded", "charge.dispute.closed", true}, // retry repairs post-update settlement enqueue
		{"refunded", "refunded", "admin_refund", true},            // admin refund pre-marks before reversal processing
		{"refunded", "succeeded", "charge.succeeded", false},
		{"pending", "disputed", "charge.dispute.created", true},
		{"failed", "succeeded", "charge.success", true},
	}
	for _, tt := range tests {
		if got := paymentWebhookTransitionProceeds(tt.current, tt.next, tt.eventType); got != tt.want {
			t.Errorf("%s -> %s (%s) = %v, want %v", tt.current, tt.next, tt.eventType, got, tt.want)
		}
	}
}
