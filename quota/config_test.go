package quota

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseSize(t *testing.T) {
	tests := []struct {
		input   string
		want    int64
		wantErr bool
	}{
		{"0", 0, false},
		{"1", 1, false},
		{"1024", 1024, false},
		{"1K", 1024, false},
		{"1k", 1024, false},
		{"2M", 2 * 1024 * 1024, false},
		{"2m", 2 * 1024 * 1024, false},
		{"3G", 3 * 1024 * 1024 * 1024, false},
		{"3g", 3 * 1024 * 1024 * 1024, false},
		{"1T", 1024 * 1024 * 1024 * 1024, false},
		{"1t", 1024 * 1024 * 1024 * 1024, false},
		{"50G", 50 * 1024 * 1024 * 1024, false},
		// Error cases
		{"", 0, true},
		{"-1", 0, true},
		{"abc", 0, true},
		{"1X", 0, true},
	}

	for _, tc := range tests {
		got, err := parseSize(tc.input)
		if tc.wantErr {
			if err == nil {
				t.Errorf("parseSize(%q) expected error, got %d", tc.input, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("parseSize(%q) unexpected error: %v", tc.input, err)
			continue
		}
		if got != tc.want {
			t.Errorf("parseSize(%q) = %d, want %d", tc.input, got, tc.want)
		}
	}
}

func writeQuotaFile(t *testing.T, content string) string {
	t.Helper()
	f, err := os.CreateTemp(t.TempDir(), "quota-*.conf")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString(content); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return f.Name()
}

func TestParseQuotaFile_Valid(t *testing.T) {
	content := `
# This is a comment

default:user  10G
default:repo  5G

user:alice    50G
user:bob      100G

repo:alice/laptop   20G
repo:alice/desktop  30G
`
	path := writeQuotaFile(t, content)
	cfg, err := ParseQuotaFile(path)
	if err != nil {
		t.Fatalf("ParseQuotaFile error: %v", err)
	}

	if cfg.DefaultUserLimit != 10*1024*1024*1024 {
		t.Errorf("DefaultUserLimit = %d, want 10G", cfg.DefaultUserLimit)
	}
	if cfg.DefaultRepoLimit != 5*1024*1024*1024 {
		t.Errorf("DefaultRepoLimit = %d, want 5G", cfg.DefaultRepoLimit)
	}
	if cfg.UserLimits["alice"] != 50*1024*1024*1024 {
		t.Errorf("UserLimits[alice] = %d, want 50G", cfg.UserLimits["alice"])
	}
	if cfg.UserLimits["bob"] != 100*1024*1024*1024 {
		t.Errorf("UserLimits[bob] = %d, want 100G", cfg.UserLimits["bob"])
	}
	if cfg.RepoLimits["alice/laptop"] != 20*1024*1024*1024 {
		t.Errorf("RepoLimits[alice/laptop] = %d, want 20G", cfg.RepoLimits["alice/laptop"])
	}
	if cfg.RepoLimits["alice/desktop"] != 30*1024*1024*1024 {
		t.Errorf("RepoLimits[alice/desktop] = %d, want 30G", cfg.RepoLimits["alice/desktop"])
	}
}

func TestParseQuotaFile_Empty(t *testing.T) {
	path := writeQuotaFile(t, "")
	cfg, err := ParseQuotaFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.UserLimits) != 0 || len(cfg.RepoLimits) != 0 {
		t.Errorf("expected empty config, got %v", cfg)
	}
}

func TestParseQuotaFile_CommentsOnly(t *testing.T) {
	content := "# just a comment\n# another\n"
	path := writeQuotaFile(t, content)
	cfg, err := ParseQuotaFile(path)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(cfg.UserLimits) != 0 {
		t.Errorf("expected empty UserLimits")
	}
}

func TestParseQuotaFile_BadSyntax(t *testing.T) {
	tests := []struct {
		name    string
		content string
	}{
		{"wrong_field_count", "user:alice 50G extra\n"},
		{"missing_colon", "alice 50G\n"},
		{"empty_name", "user: 50G\n"},
		{"bad_size", "user:alice badsize\n"},
		{"unknown_type", "group:team1 10G\n"},
		{"unknown_default", "default:group 5G\n"},
		{"one_field", "user:alice\n"},
		{"negative_size", "user:alice -10G\n"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			path := writeQuotaFile(t, tc.content)
			_, err := ParseQuotaFile(path)
			if err == nil {
				t.Errorf("expected error for %q, got nil", tc.content)
			}
		})
	}
}

func TestParseQuotaFile_NotExist(t *testing.T) {
	_, err := ParseQuotaFile(filepath.Join(t.TempDir(), "nonexistent.conf"))
	if err == nil {
		t.Error("expected error for missing file, got nil")
	}
}
