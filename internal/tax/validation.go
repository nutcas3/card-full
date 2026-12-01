package tax

import (
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/shopspring/decimal"
)

var (
	ErrInvalidPackage     = errors.New("invalid tax rule package")
	ErrInvalidRule        = errors.New("invalid tax rule")
	ErrInvalidContext     = errors.New("invalid tax context")
	ErrInvalidAmount      = errors.New("invalid tax amount")
	ErrNoApplicableRule   = errors.New("no applicable tax rule")
	ErrInvalidCalculation = errors.New("invalid tax calculation")
)

func ValidateRulePackage(pkg RulePackage) error {
	if strings.TrimSpace(pkg.Package) == "" {
		return fmt.Errorf("%w: package is required", ErrInvalidPackage)
	}
	if strings.TrimSpace(pkg.Version) == "" {
		return fmt.Errorf("%w: version is required", ErrInvalidPackage)
	}
	if strings.TrimSpace(pkg.Jurisdiction) == "" {
		return fmt.Errorf("%w: jurisdiction is required", ErrInvalidPackage)
	}
	if pkg.EffectiveFrom.IsZero() {
		return fmt.Errorf("%w: effective_from is required", ErrInvalidPackage)
	}
	if pkg.EffectiveTo != nil && !pkg.EffectiveTo.After(pkg.EffectiveFrom) {
		return fmt.Errorf("%w: effective_to must be after effective_from", ErrInvalidPackage)
	}
	if len(pkg.Rules) == 0 {
		return fmt.Errorf("%w: at least one rule is required", ErrInvalidPackage)
	}

	ruleIDs := make(map[string]struct{}, len(pkg.Rules))
	for _, rule := range pkg.Rules {
		if err := ValidateRule(rule); err != nil {
			return fmt.Errorf("%w: rule %s: %v", ErrInvalidPackage, rule.ID, err)
		}
		if _, exists := ruleIDs[rule.ID]; exists {
			return fmt.Errorf("%w: duplicate rule id %s", ErrInvalidPackage, rule.ID)
		}
		ruleIDs[rule.ID] = struct{}{}
	}
	return nil
}

func ValidateRule(rule Rule) error {
	if strings.TrimSpace(rule.ID) == "" {
		return fmt.Errorf("%w: id is required", ErrInvalidRule)
	}
	if !validFeeNature(rule.AppliesTo) {
		return fmt.Errorf("%w: unsupported applies_to %q", ErrInvalidRule, rule.AppliesTo)
	}
	if !validTaxType(rule.TaxType) {
		return fmt.Errorf("%w: unsupported tax_type %q", ErrInvalidRule, rule.TaxType)
	}
	if strings.TrimSpace(rule.Classification) == "" {
		return fmt.Errorf("%w: classification is required", ErrInvalidRule)
	}
	if rule.Rate.IsNegative() {
		return fmt.Errorf("%w: rate cannot be negative", ErrInvalidRule)
	}
	if !validRuleBase(rule.Base) {
		return fmt.Errorf("%w: unsupported base %q", ErrInvalidRule, rule.Base)
	}
	if !validRoundingMode(rule.Rounding) {
		return fmt.Errorf("%w: unsupported rounding %q", ErrInvalidRule, rule.Rounding)
	}
	if !validLiabilityDirection(rule.LiabilityDirection) {
		return fmt.Errorf("%w: unsupported liability_direction %q", ErrInvalidRule, rule.LiabilityDirection)
	}
	for key, value := range rule.Conditions {
		if err := validateCondition(key, value); err != nil {
			return err
		}
	}
	return nil
}

func ValidateContext(input Context) error {
	if strings.TrimSpace(input.ProviderCountry) == "" {
		return fmt.Errorf("%w: provider country is required", ErrInvalidContext)
	}
	if strings.TrimSpace(input.MerchantCountry) == "" {
		return fmt.Errorf("%w: merchant country is required", ErrInvalidContext)
	}
	if strings.TrimSpace(input.AcquirerCountry) == "" {
		return fmt.Errorf("%w: acquirer country is required", ErrInvalidContext)
	}
	if !validFeeNature(input.FeeNature) {
		return fmt.Errorf("%w: unsupported fee nature %q", ErrInvalidContext, input.FeeNature)
	}
	if input.Amount.IsNegative() {
		return fmt.Errorf("%w: amount cannot be negative", ErrInvalidAmount)
	}
	if input.AmountScale < 0 || input.AmountScale > 18 {
		return fmt.Errorf("%w: amount scale must be between 0 and 18", ErrInvalidAmount)
	}
	if !input.Amount.Equal(input.Amount.Truncate(input.AmountScale)) {
		return fmt.Errorf("%w: amount %s exceeds scale %d", ErrInvalidAmount, input.Amount, input.AmountScale)
	}
	if strings.TrimSpace(input.Currency) == "" {
		return fmt.Errorf("%w: currency is required", ErrInvalidContext)
	}
	if input.OccurredAt.IsZero() {
		return fmt.Errorf("%w: occurred_at is required", ErrInvalidContext)
	}
	return nil
}

func ValidateCalculation(input Context, calculation Calculation) error {
	if len(calculation.InputChecksum) != 64 {
		return fmt.Errorf("%w: input checksum is required", ErrInvalidCalculation)
	}
	if strings.TrimSpace(calculation.Evaluator) == "" {
		return fmt.Errorf("%w: evaluator is required", ErrInvalidCalculation)
	}
	for index, item := range calculation.Items {
		if strings.TrimSpace(item.RuleID) == "" {
			return fmt.Errorf("%w: item %d rule id is required", ErrInvalidCalculation, index)
		}
		if strings.TrimSpace(item.PackageID) == "" || strings.TrimSpace(item.PackageVersion) == "" {
			return fmt.Errorf("%w: item %d package identity is required", ErrInvalidCalculation, index)
		}
		if len(item.PackageChecksum) != 64 {
			return fmt.Errorf("%w: item %d package checksum is required", ErrInvalidCalculation, index)
		}
		if !validTaxType(item.TaxType) {
			return fmt.Errorf("%w: item %d unsupported tax type %q", ErrInvalidCalculation, index, item.TaxType)
		}
		if !validLiabilityDirection(item.LiabilityDirection) {
			return fmt.Errorf("%w: item %d unsupported liability direction %q", ErrInvalidCalculation, index, item.LiabilityDirection)
		}
		if item.Rate.IsNegative() || item.TaxableBase.IsNegative() || item.Amount.IsNegative() {
			return fmt.Errorf("%w: item %d amounts cannot be negative", ErrInvalidCalculation, index)
		}
		if !item.Amount.Equal(item.Amount.Truncate(input.AmountScale)) || !item.TaxableBase.Equal(item.TaxableBase.Truncate(input.AmountScale)) {
			return fmt.Errorf("%w: item %d exceeds input amount scale %d", ErrInvalidCalculation, index, input.AmountScale)
		}
	}
	return nil
}

func validateCondition(key string, value any) error {
	switch key {
	case "provider_country", "merchant_country", "issuer_country", "acquirer_country", "cardholder_country", "currency":
		if text, ok := value.(string); !ok || strings.TrimSpace(text) == "" {
			return fmt.Errorf("%w: condition %s must be a non-empty string", ErrInvalidRule, key)
		}
	case "merchant_resident", "acquirer_resident":
		if _, ok := value.(bool); !ok {
			return fmt.Errorf("%w: condition %s must be a boolean", ErrInvalidRule, key)
		}
	default:
		if strings.HasPrefix(key, "metadata.") {
			if strings.TrimSpace(strings.TrimPrefix(key, "metadata.")) == "" {
				return fmt.Errorf("%w: metadata condition key is empty", ErrInvalidRule)
			}
			switch value.(type) {
			case string, bool, int, int64, float64:
				return nil
			default:
				return fmt.Errorf("%w: metadata condition %s must be scalar", ErrInvalidRule, key)
			}
		}
		return fmt.Errorf("%w: unsupported condition %q", ErrInvalidRule, key)
	}
	return nil
}

func validFeeNature(value FeeNature) bool {
	switch value {
	case FeeNatureInterchange, FeeNatureAcquiringMDR, FeeNatureGatewayFee, FeeNatureSchemeRoyalty, FeeNatureNetworkAssessment, FeeNaturePayoutFee, FeeNatureFXSpread, FeeNatureStablecoinConversionFee, FeeNatureExemptFinancialService:
		return true
	default:
		return false
	}
}

func validTaxType(value TaxType) bool {
	switch value {
	case TaxTypeVAT, TaxTypeWHT, TaxTypeRoyalty, TaxTypeSalesTax, TaxTypeExcise, TaxTypeCustom:
		return true
	default:
		return false
	}
}

func validRuleBase(value RuleBase) bool {
	switch value {
	case RuleBaseFeeGross, RuleBaseFeeNet, RuleBaseInclusive, RuleBaseExclusive:
		return true
	default:
		return false
	}
}

func validRoundingMode(value RoundingMode) bool {
	switch value {
	case RoundingHalfUp, RoundingHalfEven, RoundingDown, RoundingUp:
		return true
	default:
		return false
	}
}

func validLiabilityDirection(value LiabilityDirection) bool {
	switch value {
	case LiabilityDirectionCollected, LiabilityDirectionWithheld, LiabilityDirectionReverseCharge, LiabilityDirectionExempt:
		return true
	default:
		return false
	}
}

func roundAmount(amount decimal.Decimal, scale int32, mode RoundingMode) decimal.Decimal {
	switch mode {
	case RoundingHalfEven:
		return amount.RoundBank(scale)
	case RoundingDown:
		return amount.RoundDown(scale)
	case RoundingUp:
		return amount.RoundUp(scale)
	default:
		return amount.Round(scale)
	}
}

func packageActiveAt(pkg RulePackage, at time.Time) bool {
	at = at.UTC()
	if at.Before(pkg.EffectiveFrom.UTC()) {
		return false
	}
	return pkg.EffectiveTo == nil || at.Before(pkg.EffectiveTo.UTC())
}
