package payments

import "testing"

func stripeDisputeEvent(eventType, status string) WebhookEvent {
	return WebhookEvent{Payload: map[string]interface{}{
		"type": eventType,
		"data": map[string]interface{}{"object": map[string]interface{}{
			"id": "dp_test", "status": status, "payment_intent": "pi_test",
		}},
	}}
}

func TestResolveStripeStatus_DisputeLifecycle(t *testing.T) {
	for _, eventType := range []string{"charge.dispute.created", "charge.dispute.updated", "charge.dispute.funds_withdrawn"} {
		if got := resolveStripeStatus(stripeDisputeEvent(eventType, "needs_response")); got != "disputed" {
			t.Fatalf("%s status = %q, want disputed", eventType, got)
		}
	}
	if got := resolveStripeStatus(stripeDisputeEvent("charge.dispute.closed", "lost")); got != "refunded" {
		t.Fatalf("lost dispute status = %q, want refunded", got)
	}
	for _, outcome := range []string{"won", "warning_closed"} {
		if got := resolveStripeStatus(stripeDisputeEvent("charge.dispute.closed", outcome)); got != "succeeded" {
			t.Fatalf("%s dispute status = %q, want succeeded", outcome, got)
		}
	}
	if got := resolveStripeStatus(stripeDisputeEvent("charge.dispute.funds_reinstated", "won")); got != "succeeded" {
		t.Fatalf("funds reinstated status = %q, want succeeded", got)
	}
}

func TestStripeDisputeProviderRefUsesPaymentIntent(t *testing.T) {
	event := stripeDisputeEvent("charge.dispute.created", "needs_response")
	if got := extractStripeProviderRef(event.Payload); got != "pi_test" {
		t.Fatalf("provider ref = %q, want pi_test", got)
	}
}

func TestStripeCheckoutSessionExposesCanonicalPaymentIntent(t *testing.T) {
	payload := map[string]interface{}{"data": map[string]interface{}{"object": map[string]interface{}{
		"id": "cs_test", "payment_intent": "pi_test",
	}}}
	if got := extractStripeProviderRef(payload); got != "cs_test" {
		t.Fatalf("initial provider ref = %q, want checkout session", got)
	}
	if got := extractStripePaymentIntentRef(payload); got != "pi_test" {
		t.Fatalf("alternate provider ref = %q, want pi_test", got)
	}
	paid := WebhookEvent{Payload: map[string]interface{}{"type": "checkout.session.completed", "data": map[string]interface{}{"object": map[string]interface{}{"payment_status": "paid"}}}}
	if got := resolveStripeStatus(paid); got != "succeeded" {
		t.Fatalf("paid checkout completion status = %q, want succeeded", got)
	}
	unpaid := WebhookEvent{Payload: map[string]interface{}{"type": "checkout.session.completed", "data": map[string]interface{}{"object": map[string]interface{}{"payment_status": "unpaid"}}}}
	if got := resolveStripeStatus(unpaid); got != "processing" {
		t.Fatalf("unpaid checkout completion status = %q, want processing", got)
	}
}

func paystackDisputeEvent(eventType, resolution string) WebhookEvent {
	data := map[string]interface{}{
		"transaction": map[string]interface{}{"reference": "tx_ref"},
		"status":      "resolved",
	}
	if resolution != "" {
		data["resolution"] = resolution
	}
	return WebhookEvent{Payload: map[string]interface{}{"event": eventType, "data": data}}
}

func TestResolvePaystackStatus_DisputeLifecycle(t *testing.T) {
	for _, eventType := range []string{"charge.dispute.create", "charge.dispute.remind"} {
		if got := resolvePaystackStatus(paystackDisputeEvent(eventType, "")); got != "disputed" {
			t.Fatalf("%s status = %q, want disputed", eventType, got)
		}
	}
	if got := resolvePaystackStatus(paystackDisputeEvent("charge.dispute.resolve", "merchant-accepted")); got != "refunded" {
		t.Fatalf("merchant-accepted status = %q, want refunded", got)
	}
	if got := resolvePaystackStatus(paystackDisputeEvent("charge.dispute.resolve", "declined")); got != "succeeded" {
		t.Fatalf("resolved declined status = %q, want succeeded", got)
	}
	pending := paystackDisputeEvent("charge.dispute.resolve", "declined")
	pending.Payload["data"].(map[string]interface{})["status"] = "awaiting-bank-feedback"
	if got := resolvePaystackStatus(pending); got != "disputed" {
		t.Fatalf("awaiting-bank-feedback declined status = %q, want disputed", got)
	}
}

func TestPaystackDisputeProviderRefUsesNestedTransaction(t *testing.T) {
	event := paystackDisputeEvent("charge.dispute.create", "")
	if got := extractPaystackProviderRef(event.Payload); got != "tx_ref" {
		t.Fatalf("provider ref = %q, want tx_ref", got)
	}
}
