package iso8583

import (
	"fmt"
	"os"

	"go.yaml.in/yaml/v3"
)

// ProfileConfig is the YAML/JSON representation of an ISO profile so
// network-certified layouts live in configuration, not code.
type ProfileConfig struct {
	Name   string                  `yaml:"name" json:"name"`
	Fields map[int]FieldSpecConfig `yaml:"fields" json:"fields"`
}

type FieldSpecConfig struct {
	Encoding string `yaml:"encoding" json:"encoding"`
	Length   string `yaml:"length" json:"length"`
	MaxBytes int    `yaml:"max_bytes" json:"max_bytes"`
}

// LoadProfile reads a profile definition from a YAML file. Unknown encodings
// or length types fail at startup rather than producing a silently wrong
// wire format.
func LoadProfile(path string) (Profile, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Profile{}, fmt.Errorf("read iso profile: %w", err)
	}
	var config ProfileConfig
	if err := yaml.Unmarshal(data, &config); err != nil {
		return Profile{}, fmt.Errorf("parse iso profile %s: %w", path, err)
	}
	profile := Profile{Name: config.Name, Fields: map[int]FieldSpec{}}
	for field, spec := range config.Fields {
		parsed, err := spec.parse()
		if err != nil {
			return Profile{}, fmt.Errorf("profile %s field %d: %w", config.Name, field, err)
		}
		profile.Fields[field] = parsed
	}
	return profile, nil
}

func (c FieldSpecConfig) parse() (FieldSpec, error) {
	spec := FieldSpec{MaxBytes: c.MaxBytes}
	switch c.Encoding {
	case "ascii", "":
		spec.Encoding = EncodingASCII
	case "bcd":
		spec.Encoding = EncodingBCD
	case "binary":
		spec.Encoding = EncodingBinary
	default:
		return spec, fmt.Errorf("unknown encoding %q", c.Encoding)
	}
	switch c.Length {
	case "fixed", "":
		spec.Length = LengthFixed
	case "llvar":
		spec.Length = LengthLLVAR
	case "lllvar":
		spec.Length = LengthLLLVAR
	default:
		return spec, fmt.Errorf("unknown length encoding %q", c.Length)
	}
	return spec, nil
}
