package storage

import (
	"errors"
	"io"
	"strings"
	"syscall"
	"testing"
	"time"
)

type diskFull struct{}

func (diskFull) Read([]byte) (int, error) { return 0, syscall.ENOSPC }

type endless struct{}

func (endless) Read(p []byte) (int, error) { clear(p); return len(p), nil }
func TestFailedWriteIsAtomic(t *testing.T) {
	v, err := Open(t.TempDir(), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	name := "projects/original.md"
	if _, err = v.WriteNote(name, "original"); err != nil {
		t.Fatal(err)
	}
	if err = v.atomicWrite(name, io.MultiReader(strings.NewReader("partial"), diskFull{})); !errors.Is(err, syscall.ENOSPC) {
		t.Fatal(err)
	}
	if n, err := v.ReadNote(name); err != nil || n.Content != "original" {
		t.Fatal(err, n)
	}
	if _, err = v.StreamAsset(endless{}); !errors.Is(err, ErrInvalid) {
		t.Fatal(err)
	}
}
