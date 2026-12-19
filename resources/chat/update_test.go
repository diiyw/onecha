package chat

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestFetchAppReleaseDownloads(t *testing.T) {
	const current = "1.2.3"
	mux := http.NewServeMux()
	server := httptest.NewTLSServer(mux)
	defer server.Close()

	hash := strings.Repeat("a", 64)
	manifest := fmt.Sprintf(`{
		"version":"1.2.10",
		"android":{"name":"onecha.apk","size":200,"sha256":%q},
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
				{"name":"onecha.apk","size":200,"sha256":%q,"downloadUrl":%q},
				{"name":"onecha-ios.plist","size":150,"sha256":%q,"downloadUrl":%q},
				{"name":"update.json","size":%d,"sha256":"%x","downloadUrl":%q}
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
	release.Assets[0].DownloadURL = "http://example.org/onecha.apk"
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
