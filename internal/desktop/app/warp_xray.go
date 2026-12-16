package desktop

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

const xrayReleaseAPI = "https://api.github.com/repos/XTLS/Xray-core/releases/latest"

func warpUnitName(routeUnit string) string {
	return strings.TrimSuffix(routeUnit, ".service") + "-warp.service"
}

func warpSystemdUnit(installDir, configPath string) string {
	return "[Unit]\nDescription=HopLink route WARP transport\nAfter=network-online.target\nWants=network-online.target\n[Service]\nType=simple\nUser=root\nWorkingDirectory=" + installDir + "\nExecStart=" + installDir + "/xray run -config " + configPath + "\nRestart=on-failure\nRestartSec=3\nTimeoutStopSec=5s\nKillMode=control-group\nLimitNOFILE=65535\nUMask=0077\n[Install]\nWantedBy=multi-user.target\n"
}

func (a *App) downloadXrayBinary(ctx context.Context, arch string) (string, error) {
	assetName := map[string]string{"amd64": "Xray-linux-64.zip", "arm64": "Xray-linux-arm64-v8a.zip"}[arch]
	if assetName == "" {
		return "", fmt.Errorf("неподдерживаемая архитектура Xray: %s", arch)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, xrayReleaseAPI, nil)
	if err != nil {
		return "", err
	}
	request.Header.Set("Accept", "application/vnd.github+json")
	request.Header.Set("User-Agent", "HopLink-desktop")
	response, err := releaseClient.Do(request)
	if err != nil {
		return "", fmt.Errorf("получить релиз Xray: %w", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("GitHub Xray releases: HTTP %d", response.StatusCode)
	}
	var release struct {
		Tag    string `json:"tag_name"`
		Assets []struct {
			Name   string `json:"name"`
			URL    string `json:"browser_download_url"`
			Digest string `json:"digest"`
		} `json:"assets"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 2<<20)).Decode(&release); err != nil {
		return "", fmt.Errorf("разобрать релиз Xray: %w", err)
	}
	var asset *struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Digest string `json:"digest"`
	}
	for i := range release.Assets {
		if release.Assets[i].Name == assetName {
			asset = &release.Assets[i]
			break
		}
	}
	if asset == nil || asset.URL == "" || !strings.HasPrefix(asset.Digest, "sha256:") {
		return "", fmt.Errorf("релиз Xray %s не содержит архив %s с SHA256", release.Tag, assetName)
	}
	download, err := http.NewRequestWithContext(ctx, http.MethodGet, asset.URL, nil)
	if err != nil {
		return "", err
	}
	download.Header.Set("User-Agent", "HopLink-desktop")
	archiveResponse, err := releaseClient.Do(download)
	if err != nil {
		return "", fmt.Errorf("скачать Xray %s: %w", release.Tag, err)
	}
	defer archiveResponse.Body.Close()
	if archiveResponse.StatusCode != http.StatusOK {
		return "", fmt.Errorf("скачивание Xray: HTTP %d", archiveResponse.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(archiveResponse.Body, 80<<20))
	if err != nil || len(data) == 0 || len(data) >= 80<<20 {
		return "", fmt.Errorf("архив Xray повреждён или превышает 80 МБ: %v", err)
	}
	digest := sha256.Sum256(data)
	if !strings.EqualFold(hex.EncodeToString(digest[:]), strings.TrimPrefix(asset.Digest, "sha256:")) {
		return "", fmt.Errorf("SHA256 архива Xray не совпадает")
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return "", err
	}
	executable, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("путь к приложению: %w", err)
	}
	var binaryFile *zip.File
	for _, file := range archive.File {
		if filepath.Base(file.Name) == "xray" {
			binaryFile = file
			break
		}
	}
	if binaryFile == nil {
		return "", fmt.Errorf("архив Xray %s не содержит исполняемый файл xray", release.Tag)
	}
	reader, err := binaryFile.Open()
	if err != nil {
		return "", err
	}
	defer reader.Close()
	output, err := os.CreateTemp(filepath.Dir(executable), ".hoplink-xray-*")
	if err != nil {
		return "", err
	}
	defer output.Close()
	if _, err := io.Copy(output, io.LimitReader(reader, 40<<20)); err != nil {
		_ = os.Remove(output.Name())
		return "", err
	}
	if err := output.Chmod(0700); err != nil {
		_ = os.Remove(output.Name())
		return "", err
	}
	a.log("Подготовлен Xray " + release.Tag + " для изолированного WARP-транспорта")
	return output.Name(), nil
}
