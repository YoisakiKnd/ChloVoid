package storage

import (
	"bytes"
	"io"
	"testing"
	"time"
)

func TestOfflinePhotoRetry(t *testing.T) {
	v, err := Open(t.TempDir(), time.UTC)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	path := "assets/2026-12/0193b5a2-7c10-7000-8000-000000000001.jpg"
	data := []byte{255, 216, 255, 1}
	for i := 0; i < 2; i++ {
		if err := v.PutPhoto(path, data); err != nil {
			t.Fatal(err)
		}
	}
	if v.PutPhoto(path, append(data, 2)) == nil || v.PutPhoto("../"+path, data) == nil || v.PutPhoto(path, []byte("text")) == nil {
		t.Fatal("accepted invalid overwrite or path")
	}
	f, err := v.OpenAsset(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	got, err := io.ReadAll(f)
	if err != nil || !bytes.Equal(got, data) {
		t.Fatal(got, err)
	}
}
