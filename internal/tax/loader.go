package tax

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

type FileEngine struct {
	directory string
	mu        sync.RWMutex
	packages  []RulePackage
}

func NewFileEngine(directory string) (*FileEngine, error) {
	engine := &FileEngine{directory: directory}
	if err := engine.Reload(context.Background()); err != nil {
		return nil, err
	}
	return engine, nil
}

func (e *FileEngine) Reload(context.Context) error {
	packages, err := LoadRulePackages(e.directory)
	if err != nil {
		return err
	}
	e.mu.Lock()
	e.packages = packages
	e.mu.Unlock()
	return nil
}

func (e *FileEngine) ActivePackages(_ context.Context, at time.Time) ([]PackageInfo, error) {
	active := e.activeRulePackages(at)

	infos := make([]PackageInfo, 0, len(active))
	for _, pkg := range active {
		infos = append(infos, PackageInfo{
			Package:       pkg.Package,
			Version:       pkg.Version,
			Jurisdiction:  pkg.Jurisdiction,
			EffectiveFrom: pkg.EffectiveFrom,
			EffectiveTo:   pkg.EffectiveTo,
			Checksum:      pkg.Checksum,
		})
	}
	return infos, nil
}

func (e *FileEngine) activeRulePackages(at time.Time) []RulePackage {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return selectActiveRulePackages(e.packages, at)
}

func selectActiveRulePackages(packages []RulePackage, at time.Time) []RulePackage {
	latest := make(map[string]RulePackage)
	for _, pkg := range packages {
		if !packageActiveAt(pkg, at) {
			continue
		}
		current, exists := latest[pkg.Package]
		if !exists || pkg.EffectiveFrom.After(current.EffectiveFrom) {
			latest[pkg.Package] = pkg
		}
	}

	active := make([]RulePackage, 0, len(latest))
	for _, pkg := range latest {
		active = append(active, pkg)
	}
	sort.Slice(active, func(i, j int) bool {
		if !active[i].EffectiveFrom.Equal(active[j].EffectiveFrom) {
			return active[i].EffectiveFrom.Before(active[j].EffectiveFrom)
		}
		if active[i].Package != active[j].Package {
			return active[i].Package < active[j].Package
		}
		return active[i].Version < active[j].Version
	})
	return active
}

func LoadRulePackages(directory string) ([]RulePackage, error) {
	entries, err := os.ReadDir(directory)
	if err != nil {
		return nil, fmt.Errorf("read tax rule directory %s: %w", directory, err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })

	packages := make([]RulePackage, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || !isRulePackageFile(entry.Name()) {
			continue
		}
		path := filepath.Join(directory, entry.Name())
		payload, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("read tax rule package %s: %w", path, err)
		}
		pkg, err := ParseRulePackage(payload, entry.Name())
		if err != nil {
			return nil, err
		}
		packages = append(packages, pkg)
	}
	if len(packages) == 0 {
		return nil, fmt.Errorf("%w: no YAML or JSON rule packages found in %s", ErrInvalidPackage, directory)
	}
	if err := validatePackageSet(packages); err != nil {
		return nil, err
	}
	sortPackagesDeterministically(packages)
	return packages, nil
}

func validatePackageSet(packages []RulePackage) error {
	versions := make(map[string]string)
	ruleIDs := make(map[string]string)
	byPackage := make(map[string][]RulePackage)
	for _, pkg := range packages {
		identity := pkg.Package + "@" + pkg.Version
		if existing, exists := versions[identity]; exists {
			return fmt.Errorf("%w: duplicate package version %s in %s and %s", ErrInvalidPackage, identity, existing, pkg.SourceFile)
		}
		versions[identity] = pkg.SourceFile
		byPackage[pkg.Package] = append(byPackage[pkg.Package], pkg)

		for _, rule := range pkg.Rules {
			if existing, exists := ruleIDs[rule.ID]; exists {
				return fmt.Errorf("%w: rule id %s is duplicated in %s and %s", ErrInvalidPackage, rule.ID, existing, pkg.SourceFile)
			}
			ruleIDs[rule.ID] = pkg.SourceFile
		}
	}

	for packageCode, versions := range byPackage {
		effectiveStarts := make(map[int64]string)
		for _, pkg := range versions {
			start := pkg.EffectiveFrom.UTC().UnixNano()
			if existing, exists := effectiveStarts[start]; exists {
				return fmt.Errorf("%w: package %s versions %s and %s have identical effective_from timestamps", ErrInvalidPackage, packageCode, existing, pkg.Version)
			}
			effectiveStarts[start] = pkg.Version
		}
	}
	return nil
}

func sortPackagesDeterministically(packages []RulePackage) {
	for index := range packages {
		sort.Slice(packages[index].Rules, func(i, j int) bool {
			left := packages[index].Rules[i]
			right := packages[index].Rules[j]
			if left.Priority != right.Priority {
				return left.Priority > right.Priority
			}
			return left.ID < right.ID
		})
	}
	sort.Slice(packages, func(i, j int) bool {
		if !packages[i].EffectiveFrom.Equal(packages[j].EffectiveFrom) {
			return packages[i].EffectiveFrom.Before(packages[j].EffectiveFrom)
		}
		if packages[i].Package != packages[j].Package {
			return packages[i].Package < packages[j].Package
		}
		return packages[i].Version < packages[j].Version
	})
}

func isRulePackageFile(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".yaml", ".yml", ".json":
		return true
	default:
		return false
	}
}
