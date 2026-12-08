package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestAndroidUpdateSelectsMatchingPatch(t *testing.T) {
	const current = "1.2.3"

	hash := strings.Repeat("a", 64)
	release := appRelease{
		Version: "1.2.10",
		Android: updateAsset{Name: "onecha.apk", SHA256: hash, Size: 200},
		AndroidPatches: map[string]updatePatch{
			"1.2.3": {
				updateAsset: updateAsset{Name: "onecha-android-v1.2.3-to-v1.2.10.hdiff", SHA256: hash, Size: 100},
				BaseSHA256:  hash,
			},
		},
	}
	commandHasPatch := func() bool {
		t.Helper()
		data, err := release.androidCommand(current)
		if err != nil {
			t.Fatal(err)
		}
		var command map[string]json.RawMessage
		if err := json.Unmarshal([]byte(data), &command); err != nil {
			t.Fatal(err)
		}
		return command["patch"] != nil
	}
	if !commandHasPatch() || releaseVersionCode(release.Version) <= releaseVersionCode(current) {
		t.Fatal("a newer release with a matching, smaller patch should offer it")
	}
	patch := release.AndroidPatches[current]
	patch.Size = release.Android.Size
	release.AndroidPatches[current] = patch
	if commandHasPatch() {
		t.Fatal("a patch as large as the APK should fall back to the APK")
	}
	delete(release.AndroidPatches, current)
	if commandHasPatch() {
		t.Fatal("an unsupported base version should fall back to the APK")
	}
}

func TestFetchAppRelease(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/valid", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"version":"1.2.10"}`))
	})
	mux.HandleFunc("/invalid", func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"version":"../latest"}`))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	release, err := fetchAppRelease(t.Context(), server.Client(), server.URL+"/valid")
	if err != nil || release == nil || release.Version != "1.2.10" {
		t.Fatalf("valid release = %+v, %v", release, err)
	}
	release, err = fetchAppRelease(t.Context(), server.Client(), server.URL+"/missing")
	if err != nil || release != nil {
		t.Fatalf("missing release = %+v, %v", release, err)
	}
	if _, err := fetchAppRelease(t.Context(), server.Client(), server.URL+"/invalid"); err == nil {
		t.Fatal("accepted a malformed version")
	}
}
