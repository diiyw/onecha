package chat

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"time"
)

type pluginDiscovery struct {
	request uint64
	cancel  context.CancelFunc
	tools   []tool
	err     error
}

func (m *Mod) openPluginForm() {
	m.setDrawerPage(drawerPluginForm)
	for _, id := range []string{"mcp-name", "mcp-url", "plugin-url"} {
		m.setFormField(id, "")
	}
	m.selectPluginType(false)
}

func (m *Mod) selectPluginType(packageForm bool) {
	if m.pluginDownload != nil {
		return
	}
	m.pendingPlugin = nil
	m.pluginPackageForm = packageForm
	m.node("plugin-type-mcp").SetAttribute("aria-pressed", strconv.FormatBool(!packageForm))
	m.node("plugin-type-package").SetAttribute("aria-pressed", strconv.FormatBool(packageForm))
	m.node("plugin-mcp-fields").SetHidden(packageForm)
	m.node("plugin-package-fields").SetHidden(!packageForm)
	m.setPluginDownloading(false)
	m.setPluginStatus("plugin-form-status", "")
}

func (m *Mod) closePluginForm() {
	m.pendingPlugin = nil
	if m.pluginDownload != nil {
		m.pluginDownload()
		m.pluginDownload = nil
	}
	m.setDrawerPage(drawerPlugins)
}

func (m *Mod) savePluginForm() {
	if m.pluginDownload != nil {
		return
	}
	if p := m.pendingPlugin; p != nil {
		m.pendingPlugin = nil
		ctx, cancel := context.WithCancel(context.Background())
		m.pluginDownload = cancel
		m.pluginDownloadID++
		id := m.pluginDownloadID
		m.setPluginDownloading(true)
		go func() {
			defer cancel()
			defs, err := runPlugin(ctx, pluginJob{Script: p.Script})
			if err == nil {
				err = json.Unmarshal([]byte(defs), &p.Script.Definitions)
			}
			m.submit(workerResult{kind: "plugin-ready", request: id, plugin: *p, err: err})
		}()
		return
	}
	if m.pluginPackageForm {
		address := strings.TrimSpace(m.controlValue("plugin-url"))
		if address == "" {
			m.setPluginStatus("plugin-form-status", m.tr("plugins.urlRequired"))
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		m.pluginDownload = cancel
		m.pluginDownloadID++
		request := m.pluginDownloadID
		m.setPluginDownloading(true)
		m.setPluginStatus("plugin-form-status", m.tr("plugins.downloading"))
		go func() {
			defer cancel()
			plugin, err := installPlugin(ctx, m.download, address)
			m.submit(workerResult{kind: "plugin", request: request, plugin: plugin, err: err})
		}()
		return
	}
	name := strings.TrimSpace(m.controlValue("mcp-name"))
	address := strings.TrimSpace(m.controlValue("mcp-url"))
	if name == "" || address == "" {
		m.setPluginStatus("plugin-form-status", m.tr("plugins.mcpRequired"))
		return
	}
	parsed, err := url.Parse(address)
	var argv []string
	stdio := !mobileHost() && json.Unmarshal([]byte(address), &argv) == nil && len(argv) > 0 && argv[0] != ""
	if !stdio && (err != nil || parsed.Hostname() == "" || parsed.Scheme != "https" && parsed.Scheme != "http") {
		m.setPluginStatus("plugin-form-status", m.tr("plugins.mcpInvalid"))
		return
	}
	for _, plugin := range m.settings.Plugins {
		if plugin.MCPURL != "" && plugin.Name == name {
			m.setPluginStatus("plugin-form-status", m.tr("plugins.duplicate"))
			return
		}
	}
	m.addPlugin(newMCPPlugin(name, address, true))
}

func (m *Mod) setPluginDownloading(downloading bool) {
	button := m.node("save-plugin")
	label := m.tr("plugins.addAndStart")
	if m.pluginPackageForm {
		label = m.tr("plugins.installPackage")
	}
	button.SetText(label)
	for _, id := range []string{"save-plugin", "plugin-type-mcp", "plugin-type-package", "plugin-url"} {
		node := m.node(id)
		if downloading {
			node.SetAttribute("disabled", "")
		} else {
			node.RemoveAttribute("disabled")
		}
	}
}

func (m *Mod) applyPlugin(result workerResult) {
	if m.pluginDownload == nil || result.request != m.pluginDownloadID {
		return
	}
	m.pluginDownload = nil
	m.setPluginDownloading(false)
	if result.err != nil {
		m.setPluginStatus("plugin-form-status", m.tr("plugins.installFailed", result.err))
		return
	}
	if result.kind == "plugin" && result.plugin.Script != nil {
		m.pendingPlugin = &result.plugin
		p := result.plugin.Script.Permissions
		var access []string
		if p.Read {
			access = append(access, m.tr("plugins.permission.read"))
		}
		if p.Write {
			access = append(access, m.tr("plugins.permission.write"))
		}
		if p.Network {
			access = append(access, m.tr("plugins.permission.network"))
		}
		if p.Shell {
			access = append(access, "shell")
		}
		description := m.tr("plugins.permission.jsOnly")
		if len(access) > 0 {
			description = strings.Join(access, m.tr("plugins.permission.separator"))
		}
		m.setPluginStatus("plugin-form-status", m.tr("plugins.permission.summary", result.plugin.Name, description))
		m.node("save-plugin").SetText(m.tr("plugins.trustInstall"))
		m.node("plugin-url").SetAttribute("disabled", "")
		return
	}
	m.addPlugin(result.plugin)
}

func (m *Mod) addPlugin(plugin Plugin) {
	plugins := slices.Clone(m.settings.Plugins)
	index := m.pluginIndex(plugin.key())
	if index >= 0 {
		plugin.Enabled = plugins[index].Enabled
		plugins[index] = plugin
	} else {
		plugins = append(plugins, plugin)
	}
	if err := checkPluginCommands(plugins); err != nil {
		m.setPluginStatus("plugin-form-status", err.Error())
		return
	}
	if err := m.savePlugins(plugins); err != nil {
		m.setPluginStatus("plugin-form-status", m.tr("save.failed", err))
		return
	}
	m.discoverPluginTools(plugin, false)
	m.setPluginStatus("plugin-status", "")
	m.renderPlugins()
	m.closePluginForm()
}

func (m *Mod) pluginIndex(key string) int {
	return slices.IndexFunc(m.settings.Plugins, func(plugin Plugin) bool { return plugin.key() == key })
}

func (m *Mod) savePlugins(plugins []Plugin) error {
	settings := m.settings
	settings.Plugins = plugins
	if err := m.store.save(settings); err != nil {
		return err
	}
	m.settings = settings
	return nil
}

func (m *Mod) togglePlugin(key string) {
	index := m.pluginIndex(key)
	if index < 0 {
		return
	}
	plugins := slices.Clone(m.settings.Plugins)
	plugins[index].Enabled = !plugins[index].Enabled
	if err := checkPluginCommands(plugins); err != nil {
		m.setPluginStatus("plugin-status", err.Error())
		return
	}
	if err := m.savePlugins(plugins); err != nil {
		m.setPluginStatus("plugin-status", m.tr("save.failed", err))
		return
	}
	m.discoverPluginTools(plugins[index], false)
	m.setPluginStatus("plugin-status", "")
	m.renderPlugins()
}

func (m *Mod) deletePlugin(key string) {
	index := m.pluginIndex(key)
	if index < 0 {
		return
	}
	plugins := slices.Delete(slices.Clone(m.settings.Plugins), index, index+1)
	if err := m.savePlugins(plugins); err != nil {
		m.setPluginStatus("plugin-status", m.tr("save.failed", err))
		return
	}
	m.stopPluginDiscovery(key)
	m.setPluginStatus("plugin-status", "")
	m.renderPlugins()
}

func (m *Mod) refreshPlugin(key string) {
	if index := m.pluginIndex(key); index >= 0 {
		m.discoverPluginTools(m.settings.Plugins[index], false)
		m.renderPlugins()
	}
}

func (m *Mod) startSavedPlugins() {
	for _, plugin := range m.settings.Plugins {
		m.discoverPluginTools(plugin, true)
	}
}

func (m *Mod) discoverPluginTools(plugin Plugin, atStartup bool) {
	key := plugin.key()
	m.stopPluginDiscovery(key)
	if !plugin.Enabled {
		return
	}
	servers := plugin.mcpServers()
	if len(servers) == 0 {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.pluginDiscoveryID++
	request := m.pluginDiscoveryID
	m.pluginDiscoveries[key] = pluginDiscovery{request: request, cancel: cancel}
	go func() {
		defer cancel()
		tools, err := discoverServerTools(ctx, servers, atStartup)
		m.submit(workerResult{kind: "plugin-tools", id: key, request: request, tools: tools, err: err})
	}()
}

func discoverServerTools(ctx context.Context, servers []pluginServer, atStartup bool) ([]tool, error) {
	var tools []tool
	var failures []error
	for _, server := range servers {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		serverCtx, stop := context.WithTimeout(ctx, time.Minute)
		client := newMCPClient()
		if atStartup && runtime.GOOS == "ios" {
			client.http.Transport = startupMCPTransport()
		}
		found, err := client.listTools(serverCtx, server.url)
		stop()
		if err != nil {
			failures = append(failures, appError("error.pluginServer", server.name, err))
			continue
		}
		for _, entry := range found {
			entry.Server, entry.URL = server.name, server.url
			tools = append(tools, entry)
		}
	}
	return tools, errors.Join(failures...)
}

func (m *Mod) stopPluginDiscovery(key string) {
	if cancel := m.pluginDiscoveries[key].cancel; cancel != nil {
		cancel()
	}
	delete(m.pluginDiscoveries, key)
}

func (m *Mod) applyPluginTools(result workerResult) {
	state, ok := m.pluginDiscoveries[result.id]
	if !ok || state.request != result.request {
		return
	}
	m.pluginDiscoveries[result.id] = pluginDiscovery{request: state.request, tools: result.tools, err: result.err}
	m.renderPlugins()
}
