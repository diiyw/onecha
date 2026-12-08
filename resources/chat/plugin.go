package chat

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"path"
	"strings"
	"time"
)

// Executable packages add an entry script to the original declarative format.
type pluginManifest struct {
	Entry       string            `json:"entry"`
	Skills      []string          `json:"skills"`
	Permissions pluginPermissions `json:"permissions"`
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Version     string            `json:"version"`
	Checksum    string            `json:"checksum"`
	Servers     []struct {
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
// plugin is registered by the caller after reviewing executable packages.
func installPlugin(ctx context.Context, client *http.Client, rawURL string) (Plugin, error) {
	parsed, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || parsed.Scheme != "https" && parsed.Scheme != "http" {
		return Plugin{}, appError("error.pluginURL")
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
		return Plugin{}, appError("error.pluginDownload", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxPluginBytes+1))
	if err != nil {
		return Plugin{}, err
	}
	if len(data) > maxPluginBytes {
		return Plugin{}, appError("error.pluginArchiveSize", maxPluginBytes>>20)
	}
	files, err := pluginFiles(data)
	if err != nil {
		return Plugin{}, err
	}
	var manifest pluginManifest
	err = json.Unmarshal(files["manifest.json"], &manifest)
	if err != nil {
		return Plugin{}, err
	}
	digest := sha256.Sum256(data)
	if manifest.Checksum != "" && !strings.EqualFold(manifest.Checksum, hex.EncodeToString(digest[:])) {
		return Plugin{}, appError("error.pluginChecksum")
	}
	plugin := Plugin{ID: manifest.ID, Name: manifest.Name, Version: manifest.Version, Enabled: true, Prompts: manifest.Prompts, Checksum: hex.EncodeToString(digest[:])}
	if plugin.ID == "" || plugin.Name == "" {
		return Plugin{}, appError("error.pluginManifestFields")
	}
	for _, server := range manifest.Servers {
		serverURL, err := url.Parse(server.URL)
		if err != nil || serverURL.Scheme != "https" && serverURL.Scheme != "http" {
			return Plugin{}, appError("error.pluginServerURL", server.Name)
		}
		plugin.Servers = append(plugin.Servers, server.Name+"|"+server.URL)
	}
	if manifest.Entry != "" {
		source, ok := files[manifest.Entry]
		if !ok || len(source) == 0 {
			return Plugin{}, appError("error.pluginEntry", manifest.Entry)
		}
		if !validAlias(plugin.ID) {
			return Plugin{}, appError("error.pluginID")
		}
		plugin.Script = &pluginScript{Entry: manifest.Entry, Source: string(source), Permissions: manifest.Permissions}
	}
	for _, skill := range manifest.Skills {
		source, ok := files[skill]
		name := path.Base(path.Dir(skill))
		if !ok || len(source) > maxSkillBytes || path.Base(skill) != "SKILL.md" || !validAlias(name) {
			return Plugin{}, appError("error.pluginSkillFile", skill)
		}
		if plugin.Skills == nil {
			plugin.Skills = map[string]string{}
		}
		if _, ok := plugin.Skills[name]; ok {
			return Plugin{}, appError("error.pluginSkillName", name)
		}
		plugin.Skills[name] = string(source)
	}
	return plugin, nil
}

func pluginFiles(data []byte) (map[string][]byte, error) {
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, err
	}
	files := map[string][]byte{}
	remaining := int64(maxPluginBytes)
	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		if !fs.ValidPath(entry.Name) || strings.Contains(entry.Name, "\\") || !entry.Mode().IsRegular() {
			return nil, appError("error.pluginArchivePath", entry.Name)
		}
		if _, ok := files[entry.Name]; ok {
			return nil, appError("error.pluginDuplicatePath", entry.Name)
		}
		if entry.UncompressedSize64 > uint64(remaining) {
			return nil, appError("error.pluginExtractedSize")
		}
		file, err := entry.Open()
		if err != nil {
			return nil, err
		}
		content, err := io.ReadAll(io.LimitReader(file, remaining+1))
		file.Close()
		if err != nil {
			return nil, err
		}
		remaining -= int64(len(content))
		if remaining < 0 {
			return nil, appError("error.pluginExtractedSize")
		}
		files[entry.Name] = content
	}
	if files["manifest.json"] == nil {
		return nil, appError("error.pluginManifestMissing")
	}
	return files, nil
}

func newDownloadClient() *http.Client {
	return &http.Client{Timeout: 2 * time.Minute}
}
