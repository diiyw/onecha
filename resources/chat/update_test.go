package chat

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/onix-engine/onix/input"
	"github.com/onix-engine/onix/module"
	"github.com/onix-engine/onix/scene"
	htmlui "github.com/onix-engine/onix/ui/html"
)

func TestFetchAppReleaseDownloads(t *testing.T) {
	const current = "1.2.3"
	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	defer server.Close()

	hash := strings.Repeat("a", 64)
	manifest := fmt.Sprintf(`{
		"version":"1.2.10",
		"android":{"name":"oneach.apk","size":200,"sha256":%q},
		"ios_ota":true
	}`, hash)
	apkURL := server.URL + "/download/full?token=abc"
	plistURL := server.URL + "/download/ota?key=xyz&v=1"
	mux.HandleFunc("/api/update", func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("repo") != releaseRepo || q.Get("current") != current || q.Has("asset") {
			t.Errorf("unexpected update query: %s", r.URL)
		}
		fmt.Fprintf(w, `{
			"repo":%q, "tag":"v1.2.10", "latestVersion":"1.2.10", "updateAvailable":true, "downloadUrl":null,
			"assets":[
				{"name":"oneach.apk","size":200,"sha256":%q,"downloadUrl":%q},
				{"name":"oneach-ios.plist","size":150,"sha256":%q,"downloadUrl":%q},
				{"name":"update.json"},
				{"name":"oneach-update.json","size":%d,"sha256":"%x","downloadUrl":%q}
			]
		}`, releaseRepo, hash, apkURL, hash, plistURL,
			len(manifest), sha256.Sum256([]byte(manifest)), server.URL+"/download/manifest")
	})
	mux.HandleFunc("/download/manifest", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, manifest)
	})

	release, err := fetchAppRelease(t.Context(), server.Client(), server.URL+"/api/update", current)
	if err != nil || release == nil || !release.newerThan(current) {
		t.Fatalf("release = %+v, %v", release, err)
	}
	if got := release.iosURL(); got != "itms-services://?action=download-manifest&url="+url.QueryEscape(plistURL) {
		t.Fatalf("OTA URL = %s", got)
	}
	release.manifest.IOSUpdateURL = "https://example.org/store"
	if got := release.iosURL(); got != release.manifest.IOSUpdateURL {
		t.Fatalf("store URL = %s", got)
	}

	checkAndroid := func() {
		t.Helper()
		data, err := release.androidCommand()
		if err != nil {
			t.Fatal(err)
		}
		var command struct {
			Version string
			APK     struct {
				URL string
				updateAsset
			}
		}
		decoder := json.NewDecoder(strings.NewReader(data))
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&command); err != nil {
			t.Fatal(err)
		}
		if command.Version != release.Version || command.APK.URL != apkURL ||
			command.APK.updateAsset != release.Assets[0].updateAsset {
			t.Fatalf("unexpected download command: %s", data)
		}
	}
	checkAndroid()
	release.manifest.Android.Size++
	if _, err := release.androidCommand(); err == nil {
		t.Fatal("accepted an APK that does not match update.json")
	}
	release.manifest = releaseManifest{}
	checkAndroid()
	release.Assets[0].DownloadURL = "http://example.org/oneach.apk"
	if _, err := release.androidCommand(); err == nil {
		t.Fatal("accepted an insecure APK URL")
	}
}

func TestFetchAppRelease(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/dev", func(w http.ResponseWriter, r *http.Request) {
		if q := r.URL.Query(); q.Get("repo") != releaseRepo || q.Has("current") {
			t.Errorf("unexpected development query: %s", r.URL)
		}
		fmt.Fprintf(w, `{"repo":%q,"tag":"v1.2.10","latestVersion":"1.2.10","updateAvailable":null}`, releaseRepo)
	})
	mux.HandleFunc("/current", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"repo":%q,"tag":"v1.2.10","latestVersion":"1.2.10","updateAvailable":false,"assets":[{"name":"update.json"}]}`, releaseRepo)
	})
	mux.HandleFunc("/invalid", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"repo":%q,"tag":"v../latest","latestVersion":"../latest"}`, releaseRepo)
	})
	mux.HandleFunc("/corrupt", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"repo":%q,"tag":"v1.2.10","latestVersion":"1.2.10","assets":[
			{"name":"update.json","size":20,"sha256":%q,"downloadUrl":"https://%s/manifest"}
		]}`, releaseRepo, strings.Repeat("0", 64), r.Host)
	})
	mux.HandleFunc("/manifest", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"version":"1.2.10"}`)
	})
	server := httptest.NewTLSServer(mux)
	defer server.Close()

	release, err := fetchAppRelease(t.Context(), server.Client(), server.URL+"/dev", "dev")
	if err != nil || release == nil || !release.newerThan("dev") || release.newerThan("1.3.0") {
		t.Fatalf("development release = %+v, %v", release, err)
	}
	release, err = fetchAppRelease(t.Context(), server.Client(), server.URL+"/current", "1.2.10")
	if err != nil || release == nil || release.newerThan("1.2.10") {
		t.Fatalf("current release = %+v, %v", release, err)
	}
	release, err = fetchAppRelease(t.Context(), server.Client(), server.URL+"/missing", "1.2.3")
	if err != nil || release != nil {
		t.Fatalf("missing release = %+v, %v", release, err)
	}
	for _, path := range []string{"/invalid", "/corrupt"} {
		if _, err := fetchAppRelease(t.Context(), server.Client(), server.URL+path, "1.2.3"); err == nil {
			t.Errorf("accepted invalid release at %s", path)
		}
	}
}

func TestReleaseRepositoryRename(t *testing.T) {
	original := releaseRepo
	t.Cleanup(func() { releaseRepo = original })
	for _, tc := range []struct {
		from, to string
		status   int
	}{
		{legacyRepo, oneachRepo, http.StatusBadGateway},
		{oneachRepo, legacyRepo, http.StatusNotFound},
	} {
		t.Run(tc.from, func(t *testing.T) {
			releaseRepo = tc.from
			server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch repo := r.URL.Query().Get("repo"); repo {
				case tc.from:
					w.WriteHeader(tc.status)
				case tc.to:
					fmt.Fprintf(w, `{"repo":%q,"tag":"v1.2.10","latestVersion":"1.2.10"}`, repo)
				default:
					t.Errorf("unexpected repository %q", repo)
				}
			}))
			defer server.Close()
			r, err := fetchAppRelease(t.Context(), server.Client(), server.URL, "dev")
			if err != nil || r == nil || r.pageURL() != "https://github.com/"+tc.to+"/releases/tag/v1.2.10" {
				t.Fatalf("release = %+v, %v", r, err)
			}
		})
	}
}

func TestLegacyReleaseAssets(t *testing.T) {
	apk := updateAsset{Name: "onecha.apk", Size: 12, SHA256: strings.Repeat("a", 64)}
	plist := updateAsset{Name: "onecha-ios.plist", Size: 10, SHA256: strings.Repeat("b", 64)}
	r := appRelease{
		Version:  "1.2.3",
		manifest: releaseManifest{Version: "1.2.3", Android: apk, IOSOTA: true},
		Assets:   []releaseAsset{{apk, "https://example.org/old.apk"}, {plist, "https://example.org/old.plist"}},
	}
	if _, err := r.androidCommand(); err != nil || !strings.Contains(r.iosURL(), "old.plist") {
		t.Fatalf("legacy release rejected: %v, %s", err, r.iosURL())
	}
	// Never silently fall back to the old APK on a checksum mismatch.
	apk.Name = "oneach.apk"
	r.manifest.Android = apk
	apk.SHA256 = strings.Repeat("c", 64)
	r.Assets = append(r.Assets, releaseAsset{apk, "https://example.org/new.apk"})
	if _, err := r.androidCommand(); err == nil {
		t.Fatal("accepted a corrupted renamed APK")
	}
}

type updateTransport struct{}

func (updateTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if !strings.HasPrefix(r.URL.String(), updateEndpoint+"?") || r.URL.Query().Get("current") != "1.0.0" {
		return nil, fmt.Errorf("unexpected update request: %v", r.URL)
	}
	body := fmt.Sprintf(`{"repo":%q,"tag":"v1.1.0","latestVersion":"1.1.0"}`, releaseRepo)
	return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
}

func TestStartupUpdatePromptAndBadges(t *testing.T) {
	version, transport := appVersion, http.DefaultTransport
	t.Cleanup(func() { appVersion, http.DefaultTransport = version, transport })
	appVersion = "1.0.0"
	m, _ := newStreamingChat(t)
	http.DefaultTransport = updateTransport{}
	content := m.context.Content()
	surface := content.Mut[htmlui.Surface](content.Root())
	surface.Width, surface.Height = 360, 780
	tick := func() {
		t.Helper()
		if err := m.Update(m.context, module.Tick{}); err != nil {
			t.Fatal(err)
		}
		if err := content.SyncHTML(); err != nil {
			t.Fatal(err)
		}
	}
	click := func(id string) {
		m.handle(module.Input{HTMLKind: htmlui.EventClick, HTMLID: id})
		tick()
	}
	checkDot := func(id string) {
		t.Helper()
		button, visible := m.node(id).Bounds()
		dot, ok := m.node(id + "-dot").Bounds()
		if !visible || !ok || dot.Width != 8 || dot.Height != 8 || dot.X < button.X || dot.Y < button.Y ||
			dot.X+dot.Width > button.X+button.Width || dot.Y+dot.Height > button.Y+button.Height {
			t.Fatalf("%s button %+v, dot %+v", id, button, dot)
		}
	}

	tick()
	if !m.updates.busy || m.updates.startupPending {
		t.Fatal("expected one startup check")
	}
	for m.updates.busy {
		select {
		case result := <-m.results:
			m.applyResult(result)
		case <-time.After(3 * time.Second):
			t.Fatal("startup check timed out")
		}
	}
	tick()
	if m.updates.promptOpen || m.updates.release == nil {
		t.Fatalf("should badge, without interrupting the streaming response: %+v", m.updates)
	}
	checkDot("open-history")
	m.active.cancel = nil
	m.active.draft = "draft"
	tick()
	if m.updates.promptOpen {
		t.Fatal("interrupted the draft")
	}
	m.active.draft = ""
	click("attach")
	if m.updates.promptOpen {
		t.Fatal("interrupted the attachment menu")
	}
	click("attach-scrim")
	if !m.updates.promptOpen {
		t.Fatal("did not prompt after returning to chat")
	}
	prompt, _ := content.HTMLNode(content.Root(), "update-prompt")
	markup, err := prompt.Serialize()
	if err != nil || !strings.Contains(markup, "发现新版本 v1.1.0") || !strings.Contains(markup, "当前版本 v1.0.0") {
		t.Fatalf("unexpected update prompt: %s (%v)", markup, err)
	}
	for _, id := range []string{"update-dialog", "update-now", "update-later"} {
		if box, ok := m.node(id).Bounds(); !ok || box.Width <= 0 || box.Height <= 0 {
			t.Fatalf("missing %s: %+v", id, box)
		}
	}
	click("open-history")
	if m.drawerPage != drawerClosed {
		t.Fatal("click reached the drawer under the prompt")
	}
	click("update-later")
	if m.updates.promptOpen {
		t.Fatal("prompt reopened after Later")
	}
	checkDot("open-history")
	click("open-history")
	checkDot("open-settings")
	click("open-settings")
	checkDot("open-about")
	click("open-about")
	checkDot("install-update")

	recheck := func(release *appRelease, err error) {
		m.updates.cancel = func() {}
		m.finishUpdateCheck(release, err)
		tick()
	}
	recheck(nil, io.ErrUnexpectedEOF)
	checkDot("install-update")
	recheck(&appRelease{Version: "1.1.0"}, nil)
	if m.updates.promptOpen {
		t.Fatal("repeated prompt for the same version")
	}
	recheck(&appRelease{Version: "1.2.0"}, nil)
	if !m.updates.promptOpen {
		t.Fatal("missing prompt for newer release")
	}
	m.handle(module.Input{Event: scene.InputEvent{Kind: scene.InputEventKeyDown, Key: input.KeyEscape}})
	if m.updates.promptOpen || m.drawerPage != drawerAbout {
		t.Fatal("Escape should dismiss only the prompt")
	}
	recheck(&appRelease{Version: "1.0.0"}, nil)
	for _, id := range []string{"open-history-dot", "open-settings-dot", "open-about-dot", "install-update-dot", "install-update", "update-prompt"} {
		node, ok := content.HTMLNode(content.Root(), id)
		if _, hidden := node.Attribute("hidden"); !ok || !hidden {
			t.Fatalf("%s is not hidden when up to date", id)
		}
	}
}

func TestUpdatePromptOpenFailure(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("uses a missing xdg-open to simulate failure")
	}
	t.Setenv("PATH", t.TempDir())
	m, _ := newStreamingChat(t)
	m.active.cancel = nil
	m.updates.cancel = func() {}
	m.finishUpdateCheck(&appRelease{Repo: releaseRepo, Version: "9999.99.99"}, nil)
	m.showUpdatePromptIfReady()
	m.handle(module.Input{HTMLKind: htmlui.EventClick, HTMLID: "update-now"})
	if m.updates.promptOpen || m.drawerPage != drawerAbout || !m.updates.busy {
		t.Fatal("update action should show progress on the About page")
	}
	for m.updates.busy {
		select {
		case result := <-m.results:
			m.applyResult(result)
		case <-time.After(3 * time.Second):
			t.Fatal("opening release page timed out")
		}
	}
	m.showUpdatePromptIfReady()
	if m.updates.promptOpen || m.updates.status != "about.installError" || m.updates.release == nil {
		t.Fatalf("missing retry after open failure: %+v", m.updates)
	}
	content := m.context.Content()
	action, _ := content.HTMLNode(content.Root(), "install-update")
	if _, disabled := action.Attribute("disabled"); disabled {
		t.Fatal("retry is disabled")
	}
}
