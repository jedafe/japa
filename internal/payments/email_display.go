package payments

import (
	"fmt"
	"strconv"
	"strings"
)

// email_display.go — presentation helpers for values rendered inside
// user-facing payment emails (ADR-055). Producers carry machine keys
// (plan slugs, purpose types) and minor-unit amounts; the email template
// layer must never leak those raw forms into a customer inbox.

// Legacy plan aliases still present on older subscription rows — the
// canonical monthly/yearly keys have constants in payments.go.
const (
	planProLegacy       = "pro"
	planProAnnualLegacy = "pro_annual"
	planBusinessLegacy  = "business"
)

// planDisplayNames maps stored plan keys to their customer-facing names.
// Keys mirror the Plan* constants in payments.go plus the legacy aliases
// still present on older subscription rows.
var planDisplayNames = map[string]string{
	planProLegacy:       "Pro",
	PlanProMonthly:      "Pro Monthly",
	PlanProYearly:       "Pro Yearly",
	planProAnnualLegacy: "Pro Annual",
	planBusinessLegacy:  "Business",
	"business_monthly":  "Business Monthly",
	"business_yearly":   "Business Yearly",
}

// humanizePlanName returns the customer-facing name for a stored plan key.
// Unknown keys fall back to a lightly humanized form ("pro_plus" → "Pro Plus")
// so a future plan renders acceptably before the map is updated.
func humanizePlanName(plan string) string {
	if name, ok := planDisplayNames[plan]; ok {
		return name
	}

	parts := strings.Split(strings.ReplaceAll(plan, "-", "_"), "_")
	for i, p := range parts {
		if p != "" {
			parts[i] = strings.ToUpper(p[:1]) + p[1:]
		}
	}

	return strings.Join(parts, " ")
}

// purposeDisplayNames maps payment purpose types (and the renewal descriptor
// used by subscription renewal receipts) to customer-facing descriptions.
var purposeDisplayNames = map[string]string{
	PurposeProMembership:     "Pro membership subscription",
	PurposeOrgBoost:          "Organization boost",
	PurposeDonation:          "Donation",
	PurposeCourseAccess:      "Course access",
	PurposeCreditPurchase:    "Credit purchase",
	PurposeAdSlot:            "Ad slot",
	PurposeFormSubmission:    "Form submission",
	PurposeServiceBookingFee: "Service booking fee",
	"subscription_renewal":   "Subscription renewal",
}

// humanizePaymentDescription returns the customer-facing description for a
// payment purpose key. Unknown keys fall back to humanized words.
func humanizePaymentDescription(desc string) string {
	if name, ok := purposeDisplayNames[desc]; ok {
		return name
	}

	return strings.ReplaceAll(strings.TrimSpace(desc), "_", " ")
}

// formatEmailMoney renders minor units display-grade: code-first uppercase
// with thousands separators — "NGN 2,500.00" — matching the template
// collection's amount style ("USD 49.00"). Zero-decimal currencies are out
// of scope: platform charges always carry two decimals.
func formatEmailMoney(amountMinor int64, currency string) string {
	negative := amountMinor < 0
	if negative {
		amountMinor = -amountMinor
	}

	major := amountMinor / 100
	cents := amountMinor % 100

	digits := strconv.FormatInt(major, 10)

	var grouped strings.Builder

	for i, d := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			grouped.WriteByte(',')
		}

		grouped.WriteRune(d)
	}

	sign := ""
	if negative {
		sign = "-"
	}

	upper := strings.ToUpper(strings.TrimSpace(currency))
	if upper == "" {
		return fmt.Sprintf("%s%s.%02d", sign, grouped.String(), cents)
	}

	return fmt.Sprintf("%s%s %s.%02d", sign, upper, grouped.String(), cents)
}

// methodDisplayNames maps payment provider keys to customer-facing method
// names. Provider keys arrive lowercase ("paystack") and must never render
// raw in a receipt.
var methodDisplayNames = map[string]string{
	"stripe":          "Stripe",
	"paystack":        "Paystack",
	"manual_transfer": "Bank transfer",
	"wallet":          "Wallet balance",
	"credits":         "Credits",
}

// humanizePaymentMethod returns the customer-facing payment method name.
func humanizePaymentMethod(method string) string {
	if name, ok := methodDisplayNames[method]; ok {
		return name
	}

	if method == "" {
		return method
	}

	return strings.ToUpper(method[:1]) + method[1:]
}
