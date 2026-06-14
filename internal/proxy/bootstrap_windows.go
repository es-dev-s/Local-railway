package proxy

import (
	"archive/zip"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const windowsNginxZipURL = "https://nginx.org/download/nginx-1.26.3.zip"

func bootstrapWindowsNginx(targetDir string) (string, error) {
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		return "", err
	}

	nginxExe := filepath.Join(targetDir, "nginx.exe")
	if fileExists(nginxExe) {
		return nginxExe, nil
	}

	zipPath := filepath.Join(targetDir, "nginx.zip")
	if err := downloadFile(windowsNginxZipURL, zipPath); err != nil {
		return "", err
	}
	defer os.Remove(zipPath)

	if err := extractNginxExe(zipPath, targetDir); err != nil {
		return "", err
	}

	if !fileExists(nginxExe) {
		return "", fmt.Errorf("nginx.exe not found after extraction")
	}
	return nginxExe, nil
}

func downloadFile(url, dest string) error {
	resp, err := http.Get(url)
	if err != nil {
		return fmt.Errorf("download nginx: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download nginx: status %d", resp.StatusCode)
	}

	out, err := os.Create(dest)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, resp.Body)
	return err
}

func extractNginxExe(zipPath, targetDir string) error {
	reader, err := zip.OpenReader(zipPath)
	if err != nil {
		return err
	}
	defer reader.Close()

	for _, file := range reader.File {
		if !strings.HasSuffix(file.Name, "nginx.exe") {
			continue
		}
		return extractZipFile(file, filepath.Join(targetDir, "nginx.exe"))
	}
	return fmt.Errorf("nginx.exe not found in archive")
}

func extractZipFile(file *zip.File, dest string) error {
	src, err := file.Open()
	if err != nil {
		return err
	}
	defer src.Close()

	out, err := os.OpenFile(dest, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o755)
	if err != nil {
		return err
	}
	defer out.Close()

	_, err = io.Copy(out, src)
	return err
}
