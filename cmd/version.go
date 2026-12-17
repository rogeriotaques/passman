package cmd

import (
	"fmt"
	"regexp"
	"strings"
)

// version is the fallback used when no version is embedded (tests, tools).
var version = "dev"

// semverPattern matches MAJOR.MINOR.PATCH with optional pre-release and build
// metadata. Leading zeros are rejected, as the semver spec requires.
var semverPattern = regexp.MustCompile(`^(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)(-[0-9A-Za-z.-]+)?(\+[0-9A-Za-z.-]+)?$`)

// SetVersion validates v as semver and makes it the version reported by
// --version. The build embeds VERSION.
func SetVersion(v string) error {
	v = strings.TrimSpace(v)
	if err := validateVersion(v); err != nil {
		return err
	}
	version = v
	rootCmd.Version = v
	rootCmd.Long = bannerText()
	return nil
}

// compareVersions returns -1, 0 or 1 when a is lower than, equal to or higher
// than b by semver precedence (build metadata ignored). Both must be valid.
func compareVersions(a, b string) int {
	coreA, preA := splitVersion(a)
	coreB, preB := splitVersion(b)
	for i := range coreA {
		if c := compareNumeric(coreA[i], coreB[i]); c != 0 {
			return c
		}
	}
	switch {
	case preA == nil && preB == nil:
		return 0
	case preA == nil:
		return 1
	case preB == nil:
		return -1
	}
	for i := 0; i < len(preA) && i < len(preB); i++ {
		if c := comparePrerelease(preA[i], preB[i]); c != 0 {
			return c
		}
	}
	return compareInts(len(preA), len(preB))
}

func splitVersion(v string) (core []string, pre []string) {
	v, _, _ = strings.Cut(v, "+")
	v, p, hasPre := strings.Cut(v, "-")
	if hasPre {
		pre = strings.Split(p, ".")
	}
	return strings.Split(v, "."), pre
}

func comparePrerelease(a, b string) int {
	numA, numB := isNumeric(a), isNumeric(b)
	switch {
	case numA && numB:
		return compareNumeric(a, b)
	case numA:
		return -1
	case numB:
		return 1
	}
	return strings.Compare(a, b)
}

// compareNumeric compares digit strings without parsing, so any length works.
func compareNumeric(a, b string) int {
	a, b = strings.TrimLeft(a, "0"), strings.TrimLeft(b, "0")
	if c := compareInts(len(a), len(b)); c != 0 {
		return c
	}
	return strings.Compare(a, b)
}

func compareInts(a, b int) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func isNumeric(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

func validateVersion(v string) error {
	if v == "" {
		return fmt.Errorf("version is empty")
	}
	if !semverPattern.MatchString(v) {
		return fmt.Errorf("version %q is not valid semver (expected MAJOR.MINOR.PATCH)", v)
	}
	return nil
}
