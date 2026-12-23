package quota

import (
	"bufio"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// QuotaConfig holds the parsed quota configuration.
type QuotaConfig struct {
	// DefaultUserLimit is the default per-user limit in bytes (0 = no limit).
	DefaultUserLimit int64
	// DefaultRepoLimit is the default per-repo limit in bytes (0 = no limit).
	DefaultRepoLimit int64
	// UserLimits maps username → limit in bytes.
	UserLimits map[string]int64
	// RepoLimits maps repo path (e.g. "alice/laptop") → limit in bytes.
	RepoLimits map[string]int64
}

// ParseQuotaFile reads and parses a quota configuration file.
//
// The file format is line-based:
//
//	# comment
//	user:<name>     <size>
//	repo:<path>     <size>
//	default:user    <size>
//	default:repo    <size>
//
// Sizes support suffixes K, M, G, T (powers of 1024). Plain integers are
// treated as bytes. Lines that are empty or start with '#' are ignored.
func ParseQuotaFile(path string) (*QuotaConfig, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()

	cfg := &QuotaConfig{
		UserLimits: make(map[string]int64),
		RepoLimits: make(map[string]int64),
	}

	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		fields := strings.Fields(line)
		if len(fields) != 2 {
			return nil, fmt.Errorf("quota file line %d: expected 2 fields, got %d", lineNo, len(fields))
		}

		key := fields[0]
		sizeStr := fields[1]

		size, err := parseSize(sizeStr)
		if err != nil {
			return nil, fmt.Errorf("quota file line %d: invalid size %q: %v", lineNo, sizeStr, err)
		}

		parts := strings.SplitN(key, ":", 2)
		if len(parts) != 2 {
			return nil, fmt.Errorf("quota file line %d: key %q must be of the form <type>:<name>", lineNo, key)
		}
		keyType := parts[0]
		keyName := parts[1]

		if keyName == "" {
			return nil, fmt.Errorf("quota file line %d: key name must not be empty", lineNo)
		}

		switch keyType {
		case "user":
			cfg.UserLimits[keyName] = size
		case "repo":
			cfg.RepoLimits[keyName] = size
		case "default":
			switch keyName {
			case "user":
				cfg.DefaultUserLimit = size
			case "repo":
				cfg.DefaultRepoLimit = size
			default:
				return nil, fmt.Errorf("quota file line %d: unknown default type %q (expected \"user\" or \"repo\")", lineNo, keyName)
			}
		default:
			return nil, fmt.Errorf("quota file line %d: unknown key type %q (expected \"user\", \"repo\", or \"default\")", lineNo, keyType)
		}
	}

	if err := scanner.Err(); err != nil {
		return nil, fmt.Errorf("quota file: read error: %v", err)
	}

	return cfg, nil
}

// parseSize parses a human-readable size string such as "50G", "100M", "1T", "512K", or a plain integer (bytes).
func parseSize(s string) (int64, error) {
	s = strings.TrimSpace(s)
	if len(s) == 0 {
		return 0, fmt.Errorf("empty size string")
	}

	multiplier := int64(1)
	numStr := s
	suffix := s[len(s)-1]
	switch suffix {
	case 'K', 'k':
		multiplier = 1024
		numStr = s[:len(s)-1]
	case 'M', 'm':
		multiplier = 1024 * 1024
		numStr = s[:len(s)-1]
	case 'G', 'g':
		multiplier = 1024 * 1024 * 1024
		numStr = s[:len(s)-1]
	case 'T', 't':
		multiplier = 1024 * 1024 * 1024 * 1024
		numStr = s[:len(s)-1]
	}

	n, err := strconv.ParseInt(numStr, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("invalid number %q: %v", numStr, err)
	}
	if n < 0 {
		return 0, fmt.Errorf("size must not be negative")
	}
	return n * multiplier, nil
}
