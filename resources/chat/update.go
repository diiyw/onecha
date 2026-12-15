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

	"github.com/diiyw/onecha/resources/chat/host"
)

// Release builds stamp these values before Onix stages the app.
var appVersion = "dev"
var releaseRepo = "diiyw/onecha"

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

type updatePatch struct {
	updateAsset
	BaseSHA256 string `json:"base_sha256"`
}

type releaseManifest struct {
	Version        string                 `json:"version"`
	Android        updateAsset            `json:"android"`
	AndroidPatches map[string]updatePatch `json:"android_patches"`
	IOSOTA         bool                   `json:"ios_ota"`
	IOSUpdateURL   string                 `json:"ios_update_url"`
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
	return "https://github.com/" + releaseRepo + "/releases/tag/v" + r.Version
}

func (r appRelease) asset(name string) releaseAsset {
	for _, asset := range r.Assets {
		if asset.Name == name {
			return asset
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
	if plist := r.asset("onecha-ios.plist"); r.manifest.IOSOTA && plist.downloadable() {
		return "itms-services://?action=download-manifest&url=" + url.QueryEscape(plist.DownloadURL)
	}
	return r.pageURL()
}

func secureUpdateURL(target *url.URL) bool {
	return target.Scheme == "https" && target.Hostname() != "" && target.User == nil
}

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
	query := url.Values{"repo": {releaseRepo}}
	if releaseVersionCode(current) != 0 {
		query.Set("current", current)
	}
	data, err := fetchUpdateData(ctx, client, endpoint+"?"+query.Encode())
	if err != nil || data == nil {
		return nil, err
	}
	var release appRelease
	if json.Unmarshal(data, &release) != nil || releaseVersionCode(release.Version) == 0 ||
		release.Repo != releaseRepo || release.Tag != "v"+release.Version {
		return nil, errors.New("invalid release metadata")
	}

	// Only update.json carries patch base hashes and iOS distribution settings.
	manifest := release.asset("update.json")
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

func (r appRelease) androidCommand(currentVersion string) (string, error) {
	apk := r.asset("onecha.apk")
	if !apk.downloadable() || (r.manifest.Version != "" && apk.updateAsset != r.manifest.Android) {
		return "", errors.New("invalid APK metadata")
	}
	type download struct {
		URL string `json:"url"`
		updateAsset
	}
	command := struct {
		Version    string    `json:"version"`
		APK        download  `json:"apk"`
		Patch      *download `json:"patch,omitempty"`
		BaseSHA256 string    `json:"base_sha256,omitempty"`
	}{
		Version: r.Version,
		APK:     download{apk.DownloadURL, apk.updateAsset},
	}
	name := "onecha-android-v" + currentVersion + "-to-v" + r.Version + ".hdiff"
	patch := r.asset(name)
	expected := r.manifest.AndroidPatches[currentVersion]
	if patch.downloadable() && patch.Size < apk.Size &&
		patch.updateAsset == expected.updateAsset && validUpdateHash(expected.BaseSHA256) {
		command.Patch = &download{patch.DownloadURL, patch.updateAsset}
		command.BaseSHA256 = expected.BaseSHA256
	}
	data, err := json.Marshal(command)
	return string(data), err
}

type updateState struct {
	release     *appRelease
	cancel      context.CancelFunc
	hostPending bool
	busy        bool
	status      string
	err         error
}

func (m *Mod) checkUpdate() {
	if m.updates.busy {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	m.updates = updateState{cancel: cancel, busy: true, status: "about.checking"}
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
	m.updates = updateState{status: "about.current"}
	switch {
	case err != nil:
		m.updates.status = "about.checkFailed"
		m.updates.err = err
	case release == nil:
		m.updates.status = "about.noRelease"
	case release.newerThan(appVersion):
		m.updates.release = release
		m.updates.status = "about.available"
	}
	m.renderAbout()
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
		command, err := release.androidCommand(appVersion)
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
	m.node("about-version").SetText(m.tr("about.version", version))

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
	action := m.node("install-update")
	action.SetHidden(release == nil)
	if release != nil {
		key := "about.openRelease"
		if runtime.GOOS == "android" || runtime.GOOS == "ios" && release.iosURL() != release.pageURL() {
			key = "about.install"
		}
		action.SetText(m.tr(key))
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
