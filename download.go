package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// maxDownload bounds any one download; agent binaries are a few hundred MB.
const maxDownload = 1 << 30

func get(ctx context.Context, url string, header http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	maps.Copy(req.Header, header)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("agents: download %s: %w", url, err)
	}
	if resp.StatusCode != http.StatusOK {
		_ = resp.Body.Close()
		return nil, fmt.Errorf("agents: download %s: %s", url, resp.Status)
	}
	return resp, nil
}

func getJSON(ctx context.Context, url string, header http.Header, v any) error {
	resp, err := get(ctx, url, header)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16<<20)).Decode(v); err != nil {
		return fmt.Errorf("agents: read %s: %w", url, err)
	}
	return nil
}

func getText(ctx context.Context, url string) (string, error) {
	resp, err := get(ctx, url, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<10))
	return strings.TrimSpace(string(data)), err
}

// downloadFile saves url to dest and fails, removing dest, unless its SHA-256
// is wantSHA.
func downloadFile(ctx context.Context, url, dest, wantSHA string) error {
	resp, err := get(ctx, url, nil)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if err := os.MkdirAll(filepath.Dir(dest), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755) //nolint:gosec // an executable
	if err != nil {
		return err
	}
	h := sha256.New()
	_, err = io.Copy(io.MultiWriter(f, h), io.LimitReader(resp.Body, maxDownload))
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		if got := hex.EncodeToString(h.Sum(nil)); got != wantSHA {
			err = fmt.Errorf("agents: checksum mismatch for %s: expected %s, got %s", url, wantSHA, got)
		}
	}
	if err != nil {
		_ = os.Remove(dest)
		return err
	}
	return nil
}

// extractTarGz writes the archive's file called name to dest.
func extractTarGz(archive, name, dest string) error {
	f, err := os.Open(archive) //nolint:gosec // a path this function chose
	if err != nil {
		return err
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		return fmt.Errorf("agents: open %s: %w", archive, err)
	}
	tr := tar.NewReader(gz)
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return fmt.Errorf("agents: no %s in %s", name, archive)
		}
		if err != nil {
			return fmt.Errorf("agents: read %s: %w", archive, err)
		}
		if h.Typeflag != tar.TypeReg || filepath.Base(h.Name) != name {
			continue
		}
		out, err := os.OpenFile(dest, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755) //nolint:gosec // an executable
		if err != nil {
			return err
		}
		_, err = io.Copy(out, io.LimitReader(tr, maxDownload))
		if cerr := out.Close(); err == nil {
			err = cerr
		}
		return err
	}
}
