package chat

import (
	"context"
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

const maxUpdateBytes = 512 << 20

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

func (a updateAsset) valid(name string) bool {
	return a.Name == name && a.Size > 0 && a.Size <= maxUpdateBytes && validUpdateHash(a.SHA256)
}

func validUpdateHash(hash string) bool {
	_, err := hex.DecodeString(hash)
	return len(hash) == 64 && err == nil
}

type updatePatch struct {
	updateAsset
	BaseSHA256 string `json:"base_sha256"`
}

type appRelease struct {
	Version        string                 `json:"version"`
	Android        updateAsset            `json:"android"`
	AndroidPatches map[string]updatePatch `json:"android_patches"`
	IOSOTA         bool                   `json:"ios_ota"`
	IOSUpdateURL   string                 `json:"ios_update_url"`
}

func (r appRelease) pageURL() string {
	return "https://github.com/" + releaseRepo + "/releases/tag/v" + r.Version
}

func (r appRelease) assetURL(name string) string {
	return "https://github.com/" + releaseRepo + "/releases/download/v" + r.Version + "/" + name
}

func (r appRelease) iosURL() string {
	if target, err := url.Parse(r.IOSUpdateURL); err == nil && secureUpdateURL(target) {
		return target.String()
	}
	if r.IOSOTA {
		return "itms-services://?action=download-manifest&url=" + url.QueryEscape(r.assetURL("onecha-ios.plist"))
	}
	return r.pageURL()
}

func secureUpdateURL(target *url.URL) bool {
	return target.Scheme == "https" && target.Hostname() != "" && target.User == nil
}

func fetchAppRelease(ctx context.Context, client *http.Client, endpoint string) (*appRelease, error) {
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
	const limit = 64 << 10
	data, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, err
	}
	var release appRelease
	if len(data) > limit || json.Unmarshal(data, &release) != nil || releaseVersionCode(release.Version) == 0 {
		return nil, errors.New("invalid release metadata")
	}
	return &release, nil
}

func (r appRelease) androidCommand(currentVersion string) (string, error) {
	if !r.Android.valid("onecha.apk") {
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
		APK:     download{r.assetURL(r.Android.Name), r.Android},
	}
	patch := r.AndroidPatches[currentVersion]
	name := "onecha-android-v" + currentVersion + "-to-v" + r.Version + ".hdiff"
	if patch.valid(name) && patch.Size < r.Android.Size && validUpdateHash(patch.BaseSHA256) {
		command.Patch = &download{r.assetURL(patch.Name), patch.updateAsset}
		command.BaseSHA256 = patch.BaseSHA256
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
		endpoint := "https://github.com/" + releaseRepo + "/releases/latest/download/update.json"
		release, err := fetchAppRelease(ctx, client, endpoint)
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
	case releaseVersionCode(release.Version) > max(1, releaseVersionCode(appVersion)):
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
