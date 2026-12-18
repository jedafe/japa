package payments

import "testing"

func TestFormatEmailMoney(t *testing.T) {
	t.Parallel()

	cases := []struct {
		minor    int64
		currency string
		want     string
	}{
		{250000, "NGN", "NGN 2,500.00"},
		{4900, "USD", "USD 49.00"},
		{100000000, "ngn", "NGN 1,000,000.00"},
		{99, "USD", "USD 0.99"},
		{-250000, "NGN", "-NGN 2,500.00"},
		{4900, "", "49.00"},
		{0, "USD", "USD 0.00"},
	}

	for _, c := range cases {
		if got := formatEmailMoney(c.minor, c.currency); got != c.want {
			t.Errorf("formatEmailMoney(%d, %q) = %q, want %q", c.minor, c.currency, got, c.want)
		}
	}
}

func TestHumanizePlanName(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		planProLegacy:     "Pro",
		PlanProMonthly:    "Pro Monthly",
		"business_yearly": "Business Yearly",
		"unknown_future":  "Unknown Future",
	}

	for in, want := range cases {
		if got := humanizePlanName(in); got != want {
			t.Errorf("humanizePlanName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestHumanizePaymentDescription(t *testing.T) {
	t.Parallel()

	if got := humanizePaymentDescription(PurposeProMembership); got != "Pro membership subscription" {
		t.Errorf("pro membership = %q", got)
	}

	if got := humanizePaymentDescription("subscription_renewal"); got != "Subscription renewal" {
		t.Errorf("renewal = %q", got)
	}

	if got := humanizePaymentDescription("custom_purpose_x"); got != "custom purpose x" {
		t.Errorf("fallback = %q", got)
	}
}

func TestHumanizePaymentMethod(t *testing.T) {
	t.Parallel()

	cases := map[string]string{
		"paystack":        "Paystack",
		"stripe":          "Stripe",
		"manual_transfer": "Bank transfer",
		"wallet":          "Wallet balance",
		"newprovider":     "Newprovider",
		"":                "",
	}

	for in, want := range cases {
		if got := humanizePaymentMethod(in); got != want {
			t.Errorf("humanizePaymentMethod(%q) = %q, want %q", in, got, want)
		}
	}
}
