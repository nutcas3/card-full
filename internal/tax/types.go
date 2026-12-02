package tax

import (
	"context"
	"errors"
	"time"

	"github.com/shopspring/decimal"
)

type FeeNature string

const (
	FeeNatureInterchange             FeeNature = "INTERCHANGE"
	FeeNatureAcquiringMDR            FeeNature = "ACQUIRING_MDR"
	FeeNatureGatewayFee              FeeNature = "GATEWAY_FEE"
	FeeNatureSchemeRoyalty           FeeNature = "SCHEME_ROYALTY"
	FeeNatureNetworkAssessment       FeeNature = "NETWORK_ASSESSMENT"
	FeeNaturePayoutFee               FeeNature = "PAYOUT_FEE"
	FeeNatureFXSpread                FeeNature = "FX_SPREAD"
	FeeNatureStablecoinConversionFee FeeNature = "STABLECOIN_CONVERSION_FEE"
	FeeNatureExemptFinancialService  FeeNature = "EXEMPT_FINANCIAL_SERVICE"
)

type Context struct {
	MerchantID        string            `json:"merchant_id"`
	ProviderCountry   string            `json:"provider_country"`
	MerchantCountry   string            `json:"merchant_country"`
	IssuerCountry     string            `json:"issuer_country"`
	AcquirerCountry   string            `json:"acquirer_country"`
	CardholderCountry string            `json:"cardholder_country,omitempty"`
	MerchantResident  bool              `json:"merchant_resident"`
	AcquirerResident  bool              `json:"acquirer_resident"`
	FeeNature         FeeNature         `json:"fee_nature"`
	Amount            decimal.Decimal   `json:"amount"`
	AmountScale       int32             `json:"amount_scale"`
	Currency          string            `json:"currency"`
	OccurredAt        time.Time         `json:"occurred_at"`
	Metadata          map[string]string `json:"metadata,omitempty"`
}

type TaxType string

const (
	TaxTypeVAT      TaxType = "VAT"
	TaxTypeWHT      TaxType = "WHT"
	TaxTypeRoyalty  TaxType = "ROYALTY"
	TaxTypeSalesTax TaxType = "SALES_TAX"
	TaxTypeExcise   TaxType = "EXCISE"
	TaxTypeCustom   TaxType = "CUSTOM"
)

type LiabilityDirection string

const (
	LiabilityDirectionCollected     LiabilityDirection = "COLLECTED"
	LiabilityDirectionWithheld      LiabilityDirection = "WITHHELD"
	LiabilityDirectionReverseCharge LiabilityDirection = "REVERSE_CHARGE"
	LiabilityDirectionExempt        LiabilityDirection = "EXEMPT"
)

type LineItem struct {
	RuleID             string             `json:"rule_id"`
	PackageID          string             `json:"package_id"`
	PackageVersion     string             `json:"package_version"`
	PackageChecksum    string             `json:"package_checksum"`
	TaxType            TaxType            `json:"tax_type"`
	Classification     string             `json:"classification"`
	Rate               decimal.Decimal    `json:"rate"`
	TaxableBase        decimal.Decimal    `json:"taxable_base"`
	Amount             decimal.Decimal    `json:"amount"`
	LiabilityDirection LiabilityDirection `json:"liability_direction"`
	RemittanceTarget   string             `json:"remittance_target"`
	Trace              map[string]any     `json:"trace,omitempty"`
}

type EvaluationTrace struct {
	RuleID          string   `json:"rule_id"`
	PackageID       string   `json:"package_id"`
	PackageVersion  string   `json:"package_version"`
	PackageChecksum string   `json:"package_checksum,omitempty"`
	Matched         bool     `json:"matched"`
	Reasons         []string `json:"reasons,omitempty"`
}

type Calculation struct {
	Items         []LineItem        `json:"items"`
	Trace         []EvaluationTrace `json:"trace"`
	Evaluator     string            `json:"evaluator"`
	InputChecksum string            `json:"input_checksum"`
}

type RulePackage struct {
	Checksum      string     `json:"checksum,omitempty" yaml:"-"`
	SourceFile    string     `json:"source_file,omitempty" yaml:"-"`
	Payload       []byte     `json:"-" yaml:"-"`
	Package       string     `json:"package" yaml:"package"`
	Version       string     `json:"version" yaml:"version"`
	Jurisdiction  string     `json:"jurisdiction" yaml:"jurisdiction"`
	EffectiveFrom time.Time  `json:"effective_from" yaml:"effective_from"`
	EffectiveTo   *time.Time `json:"effective_to,omitempty" yaml:"effective_to,omitempty"`
	Rules         []Rule     `json:"rules" yaml:"rules"`
}

type RuleBase string

const (
	RuleBaseFeeGross  RuleBase = "FEE_GROSS"
	RuleBaseFeeNet    RuleBase = "FEE_NET"
	RuleBaseInclusive RuleBase = "INCLUSIVE"
	RuleBaseExclusive RuleBase = "EXCLUSIVE"
)

type RoundingMode string

const (
	RoundingHalfUp   RoundingMode = "HALF_UP"
	RoundingHalfEven RoundingMode = "HALF_EVEN"
	RoundingDown     RoundingMode = "DOWN"
	RoundingUp       RoundingMode = "UP"
)

type Rule struct {
	ID                 string             `json:"id" yaml:"id"`
	AppliesTo          FeeNature          `json:"applies_to" yaml:"applies_to"`
	TaxType            TaxType            `json:"tax_type" yaml:"tax_type"`
	Classification     string             `json:"classification" yaml:"classification"`
	Rate               decimal.Decimal    `json:"rate" yaml:"rate"`
	Base               RuleBase           `json:"base" yaml:"base"`
	Rounding           RoundingMode       `json:"rounding" yaml:"rounding"`
	LiabilityDirection LiabilityDirection `json:"liability_direction" yaml:"liability_direction"`
	RemittanceTarget   string             `json:"remittance_target" yaml:"remittance_target"`
	Priority           int                `json:"priority" yaml:"priority"`
	Conditions         map[string]any     `json:"conditions,omitempty" yaml:"conditions,omitempty"`
}

type PackageInfo struct {
	Package       string     `json:"package"`
	Version       string     `json:"version"`
	Jurisdiction  string     `json:"jurisdiction"`
	EffectiveFrom time.Time  `json:"effective_from"`
	EffectiveTo   *time.Time `json:"effective_to,omitempty"`
	Checksum      string     `json:"checksum"`
}

type Engine interface {
	Calculate(ctx context.Context, input Context) (Calculation, error)
	Reload(ctx context.Context) error
	ActivePackages(ctx context.Context, at time.Time) ([]PackageInfo, error)
}

var ErrNotImplemented = errors.New("tax engine is not implemented yet")

type StarterEngine struct{}

func (StarterEngine) Calculate(context.Context, Context) (Calculation, error) {
	return Calculation{}, ErrNotImplemented
}

func (StarterEngine) Reload(context.Context) error {
	return ErrNotImplemented
}

func (StarterEngine) ActivePackages(context.Context, time.Time) ([]PackageInfo, error) {
	return nil, ErrNotImplemented
}

func CollectedTotal(calculation Calculation) decimal.Decimal {
	total := decimal.Zero
	for _, item := range calculation.Items {
		if item.LiabilityDirection == LiabilityDirectionCollected {
			total = total.Add(item.Amount)
		}
	}
	return total
}

func WithheldTotal(calculation Calculation) decimal.Decimal {
	total := decimal.Zero
	for _, item := range calculation.Items {
		if item.LiabilityDirection == LiabilityDirectionWithheld {
			total = total.Add(item.Amount)
		}
	}
	return total
}
