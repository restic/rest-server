package repo

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"

	"github.com/restic/rest-server/quota"
)

func TestAppendBlobIgnoresVanishedFiles(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"blob1", "blob2.rest-server-temp123", "blob3"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name), 0600); err != nil {
			t.Fatal(err)
		}
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	// an upload completes after the directory was read
	err = os.Rename(filepath.Join(dir, "blob2.rest-server-temp123"), filepath.Join(dir, "blob2"))
	if err != nil {
		t.Fatal(err)
	}

	blobs := []Blob{}
	for _, entry := range entries {
		blobs, err = appendBlob(blobs, entry)
		if err != nil {
			t.Fatalf("unexpected error for %v: %v", entry.Name(), err)
		}
	}

	want := []Blob{{Name: "blob1", Size: 5}, {Name: "blob3", Size: 5}}
	if !reflect.DeepEqual(blobs, want) {
		t.Errorf("wrong blobs returned, want %v, got %v", want, blobs)
	}
}

func TestIsInsufficientStorage(t *testing.T) {
	for _, test := range []struct {
		name string
		err  error
		want bool
	}{
		{"quota", fmt.Errorf("write: %w", quota.ErrMaxSizeExceeded), true},
		{"ENOSPC", &os.PathError{Op: "write", Path: "config", Err: syscall.ENOSPC}, true},
		{"EDQUOT", &os.PathError{Op: "write", Path: "config", Err: syscall.EDQUOT}, true},
		{"wrapped ENOSPC", fmt.Errorf("copy: %w", &os.PathError{Op: "write", Path: "config", Err: syscall.ENOSPC}), true},
		{"other path error", &os.PathError{Op: "write", Path: "config", Err: syscall.EIO}, false},
		{"unexpected EOF", io.ErrUnexpectedEOF, false},
		{"other", errors.New("boom"), false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := isInsufficientStorage(test.err); got != test.want {
				t.Errorf("isInsufficientStorage(%v) = %v, want %v", test.err, got, test.want)
			}
		})
	}
}
