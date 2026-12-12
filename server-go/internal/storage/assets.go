package storage

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
)

var assetPath = regexp.MustCompile(`^assets/[0-9]{4}-[0-9]{2}/[0-9a-f-]{36}\.(png|jpg|gif|webp|avif|pdf|bin)$`)

func (v *Vault) WriteAsset(data []byte) (string, error) {
	if len(data) == 0 || len(data) > MaxAsset {
		return "", fmt.Errorf("%w: attachment must be 1 byte to 20 MiB", ErrInvalid)
	}
	extension := map[string]string{
		"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif",
		"image/webp": "webp", "application/pdf": "pdf",
	}[http.DetectContentType(data)]
	if len(data) >= 16 && string(data[4:8]) == "ftyp" && strings.Contains(string(data[8:min(len(data), 32)]), "avif") {
		extension = "avif"
	}
	if extension == "" {
		extension = "bin"
	}
	id, err := uuid.NewRandom()
	if err != nil {
		return "", err
	}
	name := "assets/" + time.Now().In(v.Location).Format("2006-01") + "/" + id.String() + "." + extension
	return name, v.atomicWrite(name, bytes.NewReader(data))
}

func (v *Vault) OpenAsset(name string) (*os.File, error) {
	if !assetPath.MatchString(name) {
		return nil, fmt.Errorf("%w: invalid attachment path", ErrInvalid)
	}
	if err := v.noSymlinks(name); err != nil {
		return nil, err
	}
	return v.root.Open(name)
}

// PutPhoto preserves the offline URL and makes retries safe after a lost response.
func (v *Vault) PutPhoto(name string, data []byte) error {
	if !assetPath.MatchString(name) || !strings.HasSuffix(name, ".jpg") || http.DetectContentType(data) != "image/jpeg" || len(data) > MaxAsset {
		return fmt.Errorf("%w: invalid photo", ErrInvalid)
	}
	f, err := v.OpenAsset(name)
	if err == nil {
		defer f.Close()
		existing, err := io.ReadAll(io.LimitReader(f, MaxAsset+1))
		if err != nil {
			return err
		}
		if !bytes.Equal(existing, data) {
			return fmt.Errorf("%w: attachment already exists", ErrInvalid)
		}
		return nil
	}
	if !os.IsNotExist(err) && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return v.atomicWrite(name, bytes.NewReader(data))
}
