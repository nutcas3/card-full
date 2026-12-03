package iso8583

import (
	"fmt"
	"os"

	"go.yaml.in/yaml/v3"
)

// EndpointBinding maps a processor endpoint to its profile, connection, and
// credential configuration. Processor-specific field-usage differences and
// key material boundaries live here — never hardcoded in the switch logic,
// never carrying actual secret material in the repository.
type EndpointBinding struct {
	Name       string `yaml:"name" json:"name"`
	Address    string `yaml:"address" json:"address"`
	Profile    string `yaml:"profile" json:"profile"`
	AcquirerID string `yaml:"acquirer_id" json:"acquirer_id"`
	// TLSCertificatePath/KeyPath/CABundlePath configure mutual TLS. Empty
	// means plaintext — sandbox simulators only.
	TLSCertificatePath string `yaml:"tls_certificate_path" json:"tls_certificate_path,omitempty"`
	TLSKeyPath         string `yaml:"tls_key_path" json:"tls_key_path,omitempty"`
	TLSCABundlePath    string `yaml:"tls_ca_bundle_path" json:"tls_ca_bundle_path,omitempty"`
	// FieldOverrides adjust profile field usage for processor-specific
	// layouts without forking the profile: private-use fields, padding
	// conventions, presence rules the certified specification requires.
	FieldOverrides map[int]FieldSpecConfig `yaml:"field_overrides" json:"field_overrides,omitempty"`
	// KeyExchangePlaceholder documents where HSM key-exchange integration
	// attaches. Real key ceremony material never enters this repository;
	// the slot exists so certification wiring is explicit.
	KeyExchange KeyExchangeConfig `yaml:"key_exchange" json:"key_exchange,omitempty"`
}

type KeyExchangeConfig struct {
	// HSMProvider identifies the HSM integration (e.g. "pkcs11", "cloudhsm")
	// without embedding any key material.
	HSMProvider string `yaml:"hsm_provider" json:"hsm_provider,omitempty"`
	// ZMKReference/KEKReference are opaque key identifiers resolved by the
	// HSM layer at runtime — labels, never keys.
	ZMKReference string `yaml:"zmk_reference" json:"zmk_reference,omitempty"`
	KEKReference string `yaml:"kek_reference" json:"kek_reference,omitempty"`
}

// LoadEndpoints reads endpoint bindings from YAML, validating that every
// endpoint has the minimum to connect: name, address, profile.
func LoadEndpoints(path string) ([]EndpointBinding, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read endpoints: %w", err)
	}
	var document struct {
		Endpoints []EndpointBinding `yaml:"endpoints"`
	}
	if err := yaml.Unmarshal(data, &document); err != nil {
		return nil, fmt.Errorf("parse endpoints %s: %w", path, err)
	}
	for index, endpoint := range document.Endpoints {
		if endpoint.Name == "" || endpoint.Address == "" || endpoint.Profile == "" {
			return nil, fmt.Errorf("endpoint %d: name, address and profile are required", index)
		}
	}
	return document.Endpoints, nil
}

// ApplyOverrides produces the endpoint-specific profile by layering field
// overrides onto the base profile. The base is never mutated — different
// endpoints can share it with different overrides.
func (b EndpointBinding) ApplyOverrides(base Profile) Profile {
	if len(b.FieldOverrides) == 0 {
		return base
	}
	merged := Profile{Name: base.Name + "+" + b.Name, Fields: map[int]FieldSpec{}}
	for field, spec := range base.Fields {
		merged.Fields[field] = spec
	}
	for field, override := range b.FieldOverrides {
		parsed, err := override.parse()
		if err == nil {
			merged.Fields[field] = parsed
		}
	}
	return merged
}
