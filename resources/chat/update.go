package chat

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"time"

	"github.com/diiyw/oneach/resources/chat/host"
)

// Release builds stamp these values before Onix stages the app.
var appVersion = "dev"

const (
	oneachRepo = "diiyw/oneach"
	legacyRepo = "diiyw/onecha"
)

// The public repository still serves updates to installations under the old name.
var releaseRepo = legacyRepo

const (
	updateEndpoint   = "https://omu.diiyw.com/api/update"
	maxUpdateBytes   = 512 << 20
	maxMetadataBytes = 64 << 10
)

var releaseVersionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,3})\.(0|[1-9][0-9]?)\.(0|[1-9][0-9]?)$`)

func releaseVersionCode(version string) int {
	parts := releaseVersionPattern.FindStringSubmatch(version)
	if parts == nil {
		return 0
	}
	major, _ := strconv.Atoi(parts[1])
	minor, _ := strconv.Atoi(parts[2])
	patch, _ := strconv.Atoi(parts[3])
	return major*10000 + minor*100 + patch + 1
}

type updateAsset struct {
	Name   string `json:"name"`
	SHA256 string `json:"sha256"`
	Size   int64  `json:"size"`
}

func validUpdateHash(hash string) bool {
	if len(hash) != 64 {
		return false
	}
	_, err := hex.DecodeString(hash)
	return err == nil
}

type releaseManifest struct {
	Version      string      `json:"version"`
	Android      updateAsset `json:"android"`
	IOSOTA       bool        `json:"ios_ota"`
	IOSUpdateURL string      `json:"ios_update_url"`
}

type releaseAsset struct {
	updateAsset
	DownloadURL string `json:"downloadUrl"`
}

type appRelease struct {
	Repo            string         `json:"repo"`
	Tag             string         `json:"tag"`
	Version         string         `json:"latestVersion"`
	UpdateAvailable *bool          `json:"updateAvailable"`
	Assets          []releaseAsset `json:"assets"`
	manifest        releaseManifest
}

func (r appRelease) newerThan(current string) bool {
	return (r.UpdateAvailable == nil || *r.UpdateAvailable) &&
		releaseVersionCode(r.Version) > max(1, releaseVersionCode(current))
}

func (r appRelease) pageURL() string {
	return "https://github.com/" + r.Repo + "/releases/tag/v" + r.Version
}

func (r appRelease) asset(names ...string) releaseAsset {
	for _, name := range names {
		for _, asset := range r.Assets {
			if asset.Name == name {
				return asset
			}
		}
	}
	return releaseAsset{}
}

func (a releaseAsset) downloadable() bool {
	target, err := url.Parse(a.DownloadURL)
	return err == nil && secureUpdateURL(target) && a.Size > 0 && a.Size <= maxUpdateBytes && validUpdateHash(a.SHA256)
}

func (r appRelease) iosURL() string {
	if target, err := url.Parse(r.manifest.IOSUpdateURL); err == nil && secureUpdateURL(target) {
		return target.String()
	}
	if plist := r.asset("oneach-ios.plist", "onecha-ios.plist"); r.manifest.IOSOTA && plist.downloadable() {
		return "itms-services://?action=download-manifest&url=" + url.QueryEscape(plist.DownloadURL)
	}
	return r.pageURL()
}

func secureUpdateURL(target *url.URL) bool {
	return target.Scheme == "https" && target.Hostname() != "" && target.User == nil
}

var errUpdateGateway = errors.New("HTTP 502")

func fetchUpdateData(ctx context.Context, client *http.Client, endpoint string) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	response, err := client.Do(request)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotFound {
		return nil, nil
	}
	if response.StatusCode == http.StatusBadGateway {
		return nil, errUpdateGateway
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("HTTP %d", response.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(response.Body, maxMetadataBytes+1))
	if len(data) > maxMetadataBytes {
		return nil, errors.New("release metadata too large")
	}
	return data, err
}

func fetchAppRelease(ctx context.Context, client *http.Client, endpoint, current string) (*appRelease, error) {
	repo := releaseRepo
	query := url.Values{"repo": {repo}}
	if releaseVersionCode(current) != 0 {
		query.Set("current", current)
	}
	data, err := fetchUpdateData(ctx, client, endpoint+"?"+query.Encode())
	// The update service may return 502 for a redirected GitHub repository.
	// Never retry a metadata or checksum failure against a different source.
	if data == nil && (err == nil || errors.Is(err, errUpdateGateway)) && (repo == legacyRepo || repo == oneachRepo) {
		if repo == legacyRepo {
			repo = oneachRepo
		} else {
			repo = legacyRepo
		}
		query.Set("repo", repo)
		fallback, fallbackErr := fetchUpdateData(ctx, client, endpoint+"?"+query.Encode())
		if fallback != nil || err == nil {
			data, err = fallback, fallbackErr
		}
	}
	if err != nil || data == nil {
		return nil, err
	}
	var release appRelease
	if json.Unmarshal(data, &release) != nil || releaseVersionCode(release.Version) == 0 ||
		release.Repo != repo || release.Tag != "v"+release.Version {
		return nil, errors.New("invalid release metadata")
	}

	// Prefer the Oneach manifest. Earlier releases only have update.json.
	manifest := release.asset("oneach-update.json", "update.json")
	if !release.newerThan(current) || manifest.Name == "" {
		return &release, nil
	}
	if !manifest.downloadable() || manifest.Size > maxMetadataBytes {
		return nil, errors.New("invalid update.json metadata")
	}
	data, err = fetchUpdateData(ctx, client, manifest.DownloadURL)
	if err != nil {
		return nil, err
	}
	if int64(len(data)) != manifest.Size || fmt.Sprintf("%x", sha256.Sum256(data)) != manifest.SHA256 ||
		json.Unmarshal(data, &release.manifest) != nil || release.manifest.Version != release.Version {
		return nil, errors.New("invalid update.json")
	}
	return &release, nil
}

func (r appRelease) androidCommand() (string, error) {
	apk := r.asset("oneach.apk", "onecha.apk")
	if !apk.downloadable() || (r.manifest.Version != "" && apk.updateAsset != r.manifest.Android) {
		return "", errors.New("invalid APK metadata")
	}
	type download struct {
		URL string `json:"url"`
		updateAsset
	}
	command := struct {
		Version string   `json:"version"`
		APK     download `json:"apk"`
	}{
		Version: r.Version,
		APK:     download{apk.DownloadURL, apk.updateAsset},
	}
	data, err := json.Marshal(command)
	return string(data), err
}

type updateState struct {
	startupPending  bool
	promptOpen      bool
	promptedVersion string
	release         *appRelease
	cancel          context.CancelFunc
	hostPending     bool
	busy            bool
	status          string
	err             error
}

func (m *Mod) checkUpdate() {
	if m.updates.busy || m.updates.promptOpen {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	m.updates.startupPending = false
	m.updates.cancel = cancel
	m.updates.busy = true
	m.updates.status = "about.checking"
	m.updates.err = nil
	m.renderAbout()
	go func() {
		client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 || !secureUpdateURL(req.URL) {
				return errors.New("invalid release redirect")
			}
			return nil
		}}
		release, err := fetchAppRelease(ctx, client, updateEndpoint, appVersion)
		m.submit(workerResult{kind: "update-check", update: release, err: err})
	}()
}

func (m *Mod) finishUpdateCheck(release *appRelease, err error) {
	m.updates.cancel()
	m.updates.cancel = nil
	m.updates.busy = false
	m.updates.err = err
	switch {
	case err != nil:
		// A failed recheck doesn't invalidate an already verified release.
		m.updates.status = "about.checkFailed"
	case release == nil:
		m.updates.release = nil
		m.updates.status = "about.noRelease"
	case release.newerThan(appVersion):
		m.updates.release = release
		m.updates.status = "about.available"
	default:
		m.updates.release = nil
		m.updates.status = "about.current"
	}
	m.renderAbout()
}

func (m *Mod) showUpdatePromptIfReady() {
	u := &m.updates
	if u.release == nil || u.promptedVersion == u.release.Version || u.status != "about.available" {
		return
	}
	// Wait for other overlays and active conversations to finish.
	if m.loadingDir || m.hostPoll != 0 || m.closing != nil || m.dragging ||
		m.drawerPage != drawerClosed && m.drawerPage != drawerAbout ||
		m.picker != pickerClosed || m.attachOpen || m.messageEditor != nil || m.selection != nil || m.selectionPress != nil {
		return
	}
	if m.drawerPage == drawerClosed {
		if m.active.cancel != nil || m.active.draft != "" || len(m.active.pending) != 0 {
			return
		}
		content := m.context.Content()
		if field, ok := content.HTMLControl(content.Root(), "prompt"); ok && content.FocusedControl() == field {
			return
		}
	}
	u.promptedVersion = u.release.Version
	u.promptOpen = true
	m.node("update-prompt").SetHidden(false)
}

func (m *Mod) dismissUpdatePrompt(install bool) {
	m.exitOverlay("update-dialog", "update-scrim", func() {
		m.updates.promptOpen = false
		m.node("update-prompt").SetHidden(true)
		if install {
			// Keep progress, errors and retry controls visible during the native handoff.
			m.setDrawerPage(drawerAbout)
			m.installUpdate()
		}
	})
}

func (m *Mod) installUpdate() {
	release := m.updates.release
	if release == nil || m.updates.busy {
		return
	}
	if host.Available() && m.hostPoll != 0 {
		m.updates.status = "about.hostBusy"
		m.updates.err = nil
		m.renderAbout()
		return
	}
	m.updates.busy = true
	m.updates.status = "about.preparing"
	m.updates.err = nil
	m.renderAbout()
	switch runtime.GOOS {
	case "android":
		command, err := release.androidCommand()
		if err != nil {
			m.finishUpdate(err)
			return
		}
		m.hostPoll = host.Issue(host.KindInstallUpdate, command)
	case "ios":
		m.hostPoll = host.Issue(host.KindOpenUpdate, release.iosURL())
	default:
		go func() {
			m.submit(workerResult{kind: "update-open", err: openReleasePage(release.pageURL())})
		}()
		return
	}
	m.updates.hostPending = m.hostPoll != 0
	if !m.updates.hostPending {
		m.finishUpdate(host.ErrUnavailable)
	}
}

func openReleasePage(target string) error {
	switch runtime.GOOS {
	case "windows":
		return exec.Command("rundll32", "url.dll,FileProtocolHandler", target).Run()
	case "darwin":
		return exec.Command("open", target).Run()
	default:
		return exec.Command("xdg-open", target).Run()
	}
}

func (m *Mod) finishUpdate(err error) {
	m.updates.busy = false
	m.updates.err = err
	switch {
	case err != nil:
		m.updates.status = "about.installError"
	case runtime.GOOS == "android":
		m.updates.status = "about.installReady"
	default:
		m.updates.status = "about.opened"
	}
	m.renderAbout()
}

func (m *Mod) renderAbout() {
	version := appVersion
	if version == "dev" {
		version = m.tr("about.dev")
	} else {
		version = "v" + version
	}
	current := m.tr("about.version", version)
	m.node("about-version").SetText(current)
	m.node("update-current").SetText(current)

	setDisabled := func(id string) {
		if m.updates.busy {
			m.node(id).SetAttribute("disabled", "")
		} else {
			m.node(id).RemoveAttribute("disabled")
		}
	}
	setDisabled("check-update")
	setDisabled("install-update")
	release := m.updates.release
	for _, id := range []string{"open-history", "open-settings", "open-about", "install-update"} {
		m.node(id + "-dot").SetHidden(release == nil)
		if release != nil {
			m.node(id).SetAttribute("aria-describedby", "update-title")
		} else {
			m.node(id).RemoveAttribute("aria-describedby")
		}
	}
	action := m.node("install-update")
	action.SetHidden(release == nil)
	if release != nil {
		actionKey, promptKey := "about.openRelease", "about.openRelease"
		if runtime.GOOS == "android" || runtime.GOOS == "ios" && release.iosURL() != release.pageURL() {
			actionKey, promptKey = "about.install", "about.updateNow"
		}
		m.node("install-update-label").SetText(m.tr(actionKey))
		m.node("update-title").SetText(m.tr("about.updateTitle", "v"+release.Version))
		m.node("update-now").SetText(m.tr(promptKey))
	}

	status := m.node("about-status")
	status.SetHidden(m.updates.status == "")
	switch {
	case m.updates.err != nil:
		status.SetText(m.tr(m.updates.status, m.settings.Language.errorText(m.updates.err)))
	case m.updates.status == "about.available" && release != nil:
		status.SetText(m.tr(m.updates.status, "v"+release.Version))
	case m.updates.status != "":
		status.SetText(m.tr(m.updates.status))
	}
}
