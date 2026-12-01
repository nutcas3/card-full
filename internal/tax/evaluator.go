package tax

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/shopspring/decimal"
)

const DeclarativeEvaluatorVersion = "declarative/v1"

func (e *FileEngine) Calculate(_ context.Context, input Context) (Calculation, error) {
	if err := ValidateContext(input); err != nil {
		return Calculation{}, err
	}

	inputChecksum, err := ContextChecksum(input)
	if err != nil {
		return Calculation{}, err
	}

	calculation := Calculation{
		Items:         make([]LineItem, 0),
		Trace:         make([]EvaluationTrace, 0),
		Evaluator:     DeclarativeEvaluatorVersion,
		InputChecksum: inputChecksum,
	}

	type packageRule struct {
		pkg  RulePackage
		rule Rule
	}
	candidates := make([]packageRule, 0)
	for _, pkg := range e.activeRulePackages(input.OccurredAt) {
		if !packageRelevantToContext(pkg, input) {
			continue
		}
		for _, rule := range pkg.Rules {
			candidates = append(candidates, packageRule{pkg: pkg, rule: rule})
		}
	}
	sort.Slice(candidates, func(i, j int) bool {
		if candidates[i].rule.Priority != candidates[j].rule.Priority {
			return candidates[i].rule.Priority > candidates[j].rule.Priority
		}
		return candidates[i].rule.ID < candidates[j].rule.ID
	})

	for _, candidate := range candidates {
		pkg := candidate.pkg
		rule := candidate.rule
		matched, reasons := evaluateRule(rule, input)
		trace := EvaluationTrace{
			RuleID:          rule.ID,
			PackageID:       pkg.Package,
			PackageVersion:  pkg.Version,
			PackageChecksum: pkg.Checksum,
			Matched:         matched,
			Reasons:         reasons,
		}
		calculation.Trace = append(calculation.Trace, trace)
		if !matched {
			continue
		}

		taxableBase, amount, calculationTrace := calculateRuleAmounts(input, rule)
		calculation.Items = append(calculation.Items, LineItem{
			RuleID:             rule.ID,
			PackageID:          pkg.Package,
			PackageVersion:     pkg.Version,
			PackageChecksum:    pkg.Checksum,
			TaxType:            rule.TaxType,
			Classification:     rule.Classification,
			Rate:               rule.Rate,
			TaxableBase:        taxableBase,
			Amount:             amount,
			LiabilityDirection: rule.LiabilityDirection,
			RemittanceTarget:   rule.RemittanceTarget,
			Trace:              calculationTrace,
		})
	}
	return calculation, nil
}

func ContextChecksum(input Context) (string, error) {
	encoded, err := json.Marshal(input)
	if err != nil {
		return "", fmt.Errorf("%w: encode tax context for checksum: %v", ErrInvalidContext, err)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:]), nil
}

func evaluateRule(rule Rule, input Context) (bool, []string) {
	matched := true
	reasons := make([]string, 0)
	if rule.AppliesTo != input.FeeNature {
		matched = false
		reasons = append(reasons, fmt.Sprintf("fee_nature mismatch: rule=%s input=%s", rule.AppliesTo, input.FeeNature))
	}

	keys := make([]string, 0, len(rule.Conditions))
	for key := range rule.Conditions {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		expected := rule.Conditions[key]
		actual, ok := contextConditionValue(input, key)
		if !ok || !conditionValuesEqual(key, expected, actual) {
			matched = false
			reasons = append(reasons, fmt.Sprintf("condition %s mismatch: expected=%v actual=%v", key, expected, actual))
		}
	}
	if matched {
		reasons = append(reasons, "rule matched")
	}
	return matched, reasons
}

func contextConditionValue(input Context, key string) (any, bool) {
	switch key {
	case "provider_country":
		return input.ProviderCountry, true
	case "merchant_country":
		return input.MerchantCountry, true
	case "issuer_country":
		return input.IssuerCountry, true
	case "acquirer_country":
		return input.AcquirerCountry, true
	case "cardholder_country":
		return input.CardholderCountry, true
	case "currency":
		return input.Currency, true
	case "merchant_resident":
		return input.MerchantResident, true
	case "acquirer_resident":
		return input.AcquirerResident, true
	default:
		if strings.HasPrefix(key, "metadata.") {
			value, ok := input.Metadata[strings.TrimPrefix(key, "metadata.")]
			return value, ok
		}
		return nil, false
	}
}

func conditionValuesEqual(key string, expected, actual any) bool {
	switch key {
	case "provider_country", "merchant_country", "issuer_country", "acquirer_country", "cardholder_country", "currency":
		expectedText, expectedOK := expected.(string)
		actualText, actualOK := actual.(string)
		return expectedOK && actualOK && strings.EqualFold(expectedText, actualText)
	default:
		if strings.HasPrefix(key, "metadata.") {
			return fmt.Sprint(expected) == fmt.Sprint(actual)
		}
		return expected == actual
	}
}

func calculateRuleAmounts(input Context, rule Rule) (decimal.Decimal, decimal.Decimal, map[string]any) {
	var rawBase decimal.Decimal
	var rawTax decimal.Decimal
	if rule.Base == RuleBaseInclusive {
		divisor := decimal.NewFromInt(1).Add(rule.Rate)
		rawBase = input.Amount.Div(divisor)
		rawTax = input.Amount.Sub(rawBase)
	} else {
		rawBase = input.Amount
		rawTax = input.Amount.Mul(rule.Rate)
	}

	amount := roundAmount(rawTax, input.AmountScale, rule.Rounding)
	taxableBase := rawBase
	if rule.Base == RuleBaseInclusive {
		taxableBase = input.Amount.Sub(amount)
	} else {
		taxableBase = roundAmount(rawBase, input.AmountScale, rule.Rounding)
	}

	return taxableBase, amount, map[string]any{
		"base_mode":        string(rule.Base),
		"raw_taxable_base": rawBase.String(),
		"raw_tax_amount":   rawTax.String(),
		"rounding":         string(rule.Rounding),
		"scale":            input.AmountScale,
	}
}

func packageRelevantToContext(pkg RulePackage, input Context) bool {
	for _, country := range []string{input.ProviderCountry, input.MerchantCountry, input.IssuerCountry, input.AcquirerCountry, input.CardholderCountry} {
		if country != "" && strings.EqualFold(pkg.Jurisdiction, country) {
			return true
		}
	}
	return false
}
