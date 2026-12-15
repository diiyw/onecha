package chat

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func testImage(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 80, 40))); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestImageMode(t *testing.T) {
	for _, tc := range []struct {
		id               string
		imageOnly, mixed bool
	}{
		{"cn:gpt-image-2", true, false},
		{"openai/gpt-image-1.5:free", true, false},
		{"dall-e-3", true, false},
		{"flux-1-dev", true, false},
		{"models/gemini-2.5-flash-image", false, true},
		{"google/Gemini-3-Pro-Image-Preview", false, true},
		{"gpt-4o", false, false},
		{"my-image-reader", false, false},
	} {
		channel := providerChannel{ProviderConfig: ProviderConfig{Protocol: protocolOpenAI, Model: tc.id}}
		if channel.imageMode() != (tc.imageOnly || tc.mixed) {
			t.Errorf("wrong initial mode for %s", tc.id)
		}
		channel.TextOnly = true
		if channel.imageMode() != tc.imageOnly {
			t.Errorf("wrong text mode for %s", tc.id)
		}
	}
	file := attachment{Image: true, MIME: "image/png", Data: testImage(t)}
	user := message{Role: "user", Files: []attachment{file}}
	if key := validateImagePrompt("gpt-image-1", user); key != "image.promptRequired" {
		t.Fatal(key)
	}
	user.Text = "draw"
	if key := validateImagePrompt("flux-1-dev", user); key != "image.noReference" {
		t.Fatal(key)
	}
	if key := validateImagePrompt("gpt-image-1", user); key != "" {
		t.Fatal(key)
	}
	user.Files[0].Image = false
	if key := validateImagePrompt("gpt-image-1", user); key != "image.invalidReference" {
		t.Fatal(key)
	}
}

func TestGenerateImages(t *testing.T) {
	data := testImage(t)
	encoded := base64.StdEncoding.EncodeToString(data)
	reference := attachment{Name: "private.png", MIME: "image/png", Data: data, Image: true}
	for _, tc := range []struct {
		protocol            providerProtocol
		model, base, target string
		files               int
		want                []string
		result, caption     string
	}{
		{protocolOpenAI, "openai/gpt-image-1.5", "/api/chat/completions", "/api/images/generations", 0,
			[]string{`"model":"openai/gpt-image-1.5"`, `"prompt":"draw"`},
			`{"data":[{"b64_json":"%s"}]}`, ""},
		{protocolOpenAIResponses, "gpt-image-2", "/v1/responses", "/v1/images/edits", 2, nil,
			`{"data":[{"b64_json":"%s"}]}`, ""},
		{protocolGemini, "models/gemini-2.5-flash-image", "/proxy/models/old:streamGenerateContent?alt=sse", "/proxy/models/gemini-2.5-flash-image:generateContent", 1,
			[]string{`"responseModalities":["TEXT","IMAGE"]`, `"text":"draw"`, `"inlineData":{"mimeType":"image/png","data":"` + encoded},
			`{"candidates":[{"content":{"parts":[{"text":"hidden","thought":true},{"thought":true,"inlineData":{"data":"scratch"}},{"text":"done"},{"inlineData":{"mimeType":"image/png","data":"%s"}}]},"finishReason":"STOP"}]}`, "done"},
		{protocolOpenAI, "google/gemini-3-pro-image-preview", "/v1/images/generations", "/v1/chat/completions", 1,
			[]string{`"modalities":["text","image"]`, `"stream":false`, `"image_url":{"url":"data:image/png;base64,` + encoded},
			`{"choices":[{"message":{"content":"done","images":[{"image_url":{"url":"data:image/png;base64,%s"}}]}}]}`, "done"},
		{protocolOpenAIResponses, "gpt-5-image", "/v1", "/v1/responses", 0,
			[]string{`"tools":[{"type":"image_generation"}]`, `"input":[{"role":"user","content":"draw"}]`},
			`{"output":[{"type":"image_generation_call","result":"%s"}]}`, ""},
	} {
		t.Run(tc.model, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.RequestURI() != tc.target {
					t.Error("unexpected request", r.Method, r.URL)
				}
				if tc.protocol == protocolGemini {
					if r.Header.Get("x-goog-api-key") != "key" {
						t.Error("missing Gemini key")
					}
				} else if r.Header.Get("Authorization") != "Bearer key" {
					t.Error("missing API key")
				}
				if strings.HasSuffix(tc.target, "/edits") {
					if err := r.ParseMultipartForm(1 << 20); err != nil || r.FormValue("prompt") != "draw" || r.FormValue("model") != tc.model {
						t.Errorf("bad edit form %v, %v", r.Form, err)
						return
					}
					files := r.MultipartForm.File["image[]"]
					if len(files) != 2 || files[0].Header.Get("Content-Type") != "image/png" || files[0].Filename == reference.Name {
						t.Error("bad references", files)
					}
				} else {
					body, _ := io.ReadAll(r.Body)
					if !json.Valid(body) || strings.Contains(string(body), "reasoning") || strings.Contains(string(body), "system") {
						t.Errorf("unexpected request %s", body)
					}
					for _, want := range tc.want {
						if !strings.Contains(string(body), want) {
							t.Errorf("missing %s in %s", want, body)
						}
					}
				}
				fmt.Fprintf(w, tc.result, encoded)
			}))
			defer server.Close()
			p := ProviderConfig{Protocol: tc.protocol, Model: tc.model, BaseURL: server.URL + tc.base, Effort: "high"}
			user := message{Role: "user", Text: "draw", Files: []attachment{reference, reference}[:tc.files]}
			files, text, err := newLLMClient().generateImages(t.Context(), p, "key", user)
			if err != nil || text != tc.caption || len(files) != 1 || !files[0].Image || files[0].MIME != "image/png" || !bytes.Equal(files[0].Data, data) {
				t.Fatalf("got %v, %q, %v", files, text, err)
			}
			if files[0].preview.Bounds().Size() != image.Pt(80, 40) {
				t.Fatal("generated image was cropped")
			}
		})
	}
}

func TestImageURLAndErrors(t *testing.T) {
	data := testImage(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/original":
			if r.Method != "GET" || r.Header.Get("Authorization") != "" || r.URL.RawQuery != "signed=1" {
				t.Error("invalid image download", r.URL, r.Header)
			}
			w.Write(data)
		case "/ok/images/generations":
			fmt.Fprintf(w, `{"data":[{"url":"http://%s/original?signed=1"},{"b64_json":"%s"}]}`, r.Host, base64.StdEncoding.EncodeToString(data))
		case "/invalid/images/generations":
			fmt.Fprint(w, `{"data":[{"b64_json":"dGVzdA=="}]}`)
		case "/truncated/images/generations":
			fmt.Fprintf(w, `{"data":[{"b64_json":"%s"}]}`, base64.StdEncoding.EncodeToString(data[:len(data)-12]))
		case "/blocked/images/generations":
			fmt.Fprint(w, `{"promptFeedback":{"blockReason":"SAFETY"}}`)
		default:
			fmt.Fprint(w, `{"data":[]}`)
		}
	}))
	defer server.Close()
	for _, path := range []string{"ok", "invalid", "truncated", "blocked", "empty"} {
		p := ProviderConfig{Protocol: protocolOpenAI, BaseURL: server.URL + "/" + path, Model: "gpt-image-1"}
		files, _, err := newLLMClient().generateImages(t.Context(), p, "secret", message{Role: "user", Text: "draw"})
		if path == "ok" {
			if err != nil || len(files) != 2 || files[0].ThumbURL == files[1].ThumbURL || !bytes.Equal(data, files[0].Data) {
				t.Fatal("bad download", files, err)
			}
		} else if err == nil || len(files) != 0 {
			t.Fatal("expected an error for", path)
		}
	}
}
