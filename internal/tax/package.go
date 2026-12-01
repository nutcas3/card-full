package tax

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"

	"go.yaml.in/yaml/v3"
)

func ParseRulePackage(payload []byte, sourceFile string) (RulePackage, error) {
	if len(payload) == 0 {
		return RulePackage{}, fmt.Errorf("%w: package payload is empty", ErrInvalidPackage)
	}

	decoder := yaml.NewDecoder(bytes.NewReader(payload))
	decoder.KnownFields(true)
	var pkg RulePackage
	if err := decoder.Decode(&pkg); err != nil {
		return RulePackage{}, fmt.Errorf("%w: decode %s: %v", ErrInvalidPackage, sourceFile, err)
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return RulePackage{}, fmt.Errorf("%w: %s must contain exactly one document", ErrInvalidPackage, sourceFile)
	}

	pkg.Checksum = RulePackageChecksum(payload)
	pkg.SourceFile = sourceFile
	pkg.Payload = append([]byte(nil), payload...)
	if err := ValidateRulePackage(pkg); err != nil {
		return RulePackage{}, err
	}
	return pkg, nil
}

func RulePackageChecksum(payload []byte) string {
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}
