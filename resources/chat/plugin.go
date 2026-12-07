package chat

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// pluginManifest is the only accepted plugin package format. A plugin
// declares MCP servers and prompt fragments; Onecha never executes code from a
// downloaded package.
type pluginManifest struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Version  string `json:"version"`
	Checksum string `json:"checksum"`
	Servers  []struct {
		Name string `json:"name"`
		URL  string `json:"url"`
	} `json:"servers"`
	Prompts []string `json:"prompts"`
}

// maxPluginBytes bounds a downloaded package and its expanded size.
const maxPluginBytes = 8 << 20

func newMCPPlugin(name, address string, enabled bool) Plugin {
	digest := sha256.Sum256([]byte(name + "\x00" + address))
	return Plugin{ID: hex.EncodeToString(digest[:16]), Name: name, Enabled: enabled, MCPURL: address}
}

// key keeps manifest IDs separate from manually added MCP plugins.
func (p Plugin) key() string {
	if p.MCPURL != "" {
		return "mcp-" + p.ID
	}
	return "package-" + base64.RawURLEncoding.EncodeToString([]byte(p.ID))
}

type pluginServer struct{ name, url string }

func (p Plugin) mcpServers() []pluginServer {
	if p.MCPURL != "" {
		return []pluginServer{{name: p.Name, url: p.MCPURL}}
	}
	servers := make([]pluginServer, 0, len(p.Servers))
	for _, entry := range p.Servers {
		if name, address, ok := strings.Cut(entry, "|"); ok && address != "" {
			servers = append(servers, pluginServer{name: name, url: address})
		}
	}
	return servers
}

// installPlugin downloads, verifies and reads one plugin package. The returned
// plugin is registered by the caller; nothing from the package is executed.
func installPlugin(ctx context.Context, client *http.Client, rawURL string) (Plugin, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme != "https" && parsed.Scheme != "http" {
		return Plugin{}, fmt.Errorf("插件地址必须是 http(s) 链接")
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, parsed.String(), nil)
	if err != nil {
		return Plugin{}, err
	}
	response, err := client.Do(request)
	if err != nil {
		return Plugin{}, err
	}
	defer response.Body.Close()
	if response.StatusCode/100 != 2 {
		return Plugin{}, fmt.Errorf("下载失败：%d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxPluginBytes+1))
	if err != nil {
		return Plugin{}, err
	}
	if len(data) > maxPluginBytes {
		return Plugin{}, fmt.Errorf("插件包超过 %d MB", maxPluginBytes>>20)
	}
	manifest, err := readPluginManifest(data)
	if err != nil {
		return Plugin{}, err
	}
	digest := sha256.Sum256(data)
	if manifest.Checksum != "" && !strings.EqualFold(manifest.Checksum, hex.EncodeToString(digest[:])) {
		return Plugin{}, fmt.Errorf("插件校验和不匹配")
	}
	plugin := Plugin{ID: manifest.ID, Name: manifest.Name, Version: manifest.Version, Enabled: true, Prompts: manifest.Prompts, Checksum: hex.EncodeToString(digest[:])}
	if plugin.ID == "" || plugin.Name == "" {
		return Plugin{}, fmt.Errorf("manifest 缺少 id 或 name")
	}
	for _, server := range manifest.Servers {
		serverURL, err := url.Parse(server.URL)
		if err != nil || serverURL.Scheme != "https" && serverURL.Scheme != "http" {
			return Plugin{}, fmt.Errorf("插件服务器地址无效：%s", server.Name)
		}
		plugin.Servers = append(plugin.Servers, server.Name+"|"+server.URL)
	}
	return plugin, nil
}

func readPluginManifest(data []byte) (pluginManifest, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return pluginManifest{}, fmt.Errorf("插件包不是有效的 zip：%w", err)
	}
	var total int64
	for _, file := range archive.File {
		total += int64(file.UncompressedSize64)
		if total > maxPluginBytes {
			return pluginManifest{}, fmt.Errorf("插件解压后超过 %d MB", maxPluginBytes>>20)
		}
		if path.Clean(file.Name) != "manifest.json" {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			return pluginManifest{}, err
		}
		manifestData, err := io.ReadAll(io.LimitReader(reader, 1<<20))
		reader.Close()
		if err != nil {
			return pluginManifest{}, err
		}
		var manifest pluginManifest
		if err := json.Unmarshal(manifestData, &manifest); err != nil {
			return pluginManifest{}, fmt.Errorf("manifest.json 无法解析：%w", err)
		}
		return manifest, nil
	}
	return pluginManifest{}, fmt.Errorf("插件包缺少 manifest.json")
}

func newDownloadClient() *http.Client {
	return &http.Client{Timeout: 2 * time.Minute}
}
