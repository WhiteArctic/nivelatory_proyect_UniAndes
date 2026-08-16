package convert

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"
)

func ZipDirectory(sourceDir, destination string) (int64, string, error) {
	out, err := os.OpenFile(destination, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0640)
	if err != nil {
		return 0, "", err
	}
	defer out.Close()
	hash := sha256.New()
	multi := io.MultiWriter(out, hash)
	zw := zip.NewWriter(multi)
	files, err := AllFiles(sourceDir)
	if err != nil {
		return 0, "", err
	}
	for _, name := range files {
		in, err := os.Open(filepath.Join(sourceDir, name))
		if err != nil {
			zw.Close()
			return 0, "", err
		}
		header := &zip.FileHeader{Name: name, Method: zip.Deflate}
		header.SetMode(0640)
		w, err := zw.CreateHeader(header)
		if err == nil {
			_, err = io.Copy(w, in)
		}
		in.Close()
		if err != nil {
			zw.Close()
			return 0, "", err
		}
	}
	if err = zw.Close(); err != nil {
		return 0, "", err
	}
	info, err := out.Stat()
	if err != nil {
		return 0, "", err
	}
	return info.Size(), hex.EncodeToString(hash.Sum(nil)), nil
}
