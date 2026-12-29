package chat

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"io"
	"mime/multipart"
	"net/http"
	"net/textproto"
	"net/url"
	"slices"
	"strings"
)

// Bound a whole turn, including URL downloads. Its base64-encoded files must
// fit in a single JSONL history record.
const maxGeneratedBytes = 32 << 20

func validateImagePrompt(model string, user message) string {
	if strings.TrimSpace(user.Text) == "" {
		return "image.promptRequired"
	}
	if len(user.Files) > 0 && !slices.Contains(lookupPickerModel(model).capabilities, "image") {
		return "image.noReference"
	}
	total := 0
	for _, file := range user.Files {
		if !file.Image || len(file.Data) == 0 {
			return "image.invalidReference"
		}
		total += len(file.Data)
		if total > maxGeneratedBytes {
			return "image.tooLarge"
		}
	}
	return ""
}

func (p ProviderConfig) imageRequest(ctx context.Context, key string, user message) (*http.Request, error) {
	// Reference images may come from a chat draft or a previous generation.
	// Convert on the request worker without changing the transcript's files.
	user.Files = slices.Clone(user.Files)
	remaining := maxGeneratedBytes
	for i := range user.Files {
		file := &user.Files[i]
		data, kind, err := chatImageData(file.Data, false)
		if err == image.ErrFormat {
			return nil, appError("image.invalidReference")
		}
		if err != nil {
			return nil, err
		}
		remaining -= len(data)
		if remaining < 0 {
			return nil, appError("image.tooLarge")
		}
		file.Data, file.MIME = data, kind
	}
	base, err := p.apiBase()
	if err != nil {
		return nil, err
	}
	var payload any
	var body bytes.Buffer
	contentType := "application/json"
	endpoint := base
	switch {
	case p.Protocol == protocolGemini:
		model := strings.TrimPrefix(p.Model, "models/")
		endpoint = base.JoinPath("models", url.PathEscape(model)+":generateContent")
		query := endpoint.Query()
		query.Del("alt")
		endpoint.RawQuery = query.Encode()
		payload = geminiRequest{
			Contents:         []geminiContent{{Role: "user", Parts: geminiMessageParts(encodeMessage(user))}},
			GenerationConfig: map[string]any{"responseModalities": []string{"TEXT", "IMAGE"}},
		}
	case lookupPickerModel(p.Model).imageOnly:
		if len(user.Files) == 0 {
			endpoint = base.JoinPath("images/generations")
			payload = map[string]string{"model": p.Model, "prompt": user.Text}
		} else {
			endpoint = base.JoinPath("images/edits")
			contentType, err = p.writeImageEdit(&body, user)
			if err != nil {
				return nil, err
			}
		}
	case p.Protocol == protocolOpenAIResponses:
		endpoint = base.JoinPath("responses")
		request := makeResponsesRequest(chatRequest{Model: p.Model, Messages: []chatMessage{encodeMessage(user)}})
		payload = map[string]any{
			"model": p.Model, "input": request.Input, "store": false,
			"tools":       []map[string]string{{"type": "image_generation"}},
			"tool_choice": map[string]string{"type": "image_generation"},
		}
	default:
		endpoint = base.JoinPath("chat/completions")
		payload = map[string]any{
			"model": p.Model, "messages": []chatMessage{encodeMessage(user)},
			"modalities": []string{"text", "image"}, "stream": false,
		}
	}
	if payload != nil {
		if err := json.NewEncoder(&body).Encode(payload); err != nil {
			return nil, err
		}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint.String(), &body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", contentType)
	req.Header.Set("Accept", "application/json")
	p.authenticate(req, key)
	return req, nil
}

func (p ProviderConfig) writeImageEdit(out io.Writer, user message) (string, error) {
	w := multipart.NewWriter(out)
	if err := w.WriteField("model", p.Model); err != nil {
		return "", err
	}
	if err := w.WriteField("prompt", user.Text); err != nil {
		return "", err
	}
	field := "image"
	if len(user.Files) > 1 {
		field = "image[]"
	}
	for i, file := range user.Files {
		// Keep local filenames and paths out of multipart headers.
		name := fmt.Sprintf("reference-%d.%s", i+1, strings.TrimPrefix(file.MIME, "image/"))
		part, err := w.CreatePart(textproto.MIMEHeader{
			"Content-Disposition": {multipart.FileContentDisposition(field, name)},
			"Content-Type":        {file.MIME},
		})
		if err != nil {
			return "", err
		}
		if _, err = part.Write(file.Data); err != nil {
			return "", err
		}
	}
	return w.FormDataContentType(), w.Close()
}

type imageSource struct {
	Base64 string `json:"b64_json"`
	URL    string `json:"url"`
}

type imageResponse struct {
	geminiStreamChunk
	Data    []imageSource `json:"data"`
	Choices []struct {
		Message struct {
			Content json.RawMessage `json:"content"`
			Images  []chatPart      `json:"images"`
		} `json:"message"`
	} `json:"choices"`
	Output []struct {
		Type    string     `json:"type"`
		Result  string     `json:"result"`
		Content []chatPart `json:"content"`
	} `json:"output"`
}

func (r *imageResponse) images() ([]imageSource, string, error) {
	if r.Error != nil {
		return nil, "", fmt.Errorf("%s", r.Error.Message)
	}
	if reason := r.PromptFeedback.BlockReason; reason != "" && reason != "BLOCK_REASON_UNSPECIFIED" {
		return nil, "", appError("error.geminiRefused", reason, r.PromptFeedback.BlockReasonMessage)
	}
	sources := r.Data
	var caption strings.Builder
	appendParts := func(parts []chatPart) {
		for _, part := range parts {
			if part.ImageURL != nil {
				sources = append(sources, imageSource{URL: part.ImageURL.URL})
			} else {
				caption.WriteString(part.Text)
			}
		}
	}
	if len(r.Choices) > 0 {
		msg := r.Choices[0].Message
		var text string
		if json.Unmarshal(msg.Content, &text) == nil {
			caption.WriteString(text)
		} else if len(msg.Content) > 0 {
			var parts []chatPart
			if err := json.Unmarshal(msg.Content, &parts); err != nil {
				return nil, "", appError("image.invalid")
			}
			appendParts(parts)
		}
		appendParts(msg.Images)
	}
	for _, item := range r.Output {
		switch item.Type {
		case "image_generation_call":
			sources = append(sources, imageSource{Base64: item.Result})
		case "message":
			appendParts(item.Content)
		}
	}
	if len(r.Candidates) > 0 {
		candidate := r.Candidates[0]
		for _, part := range candidate.Content.Parts {
			if part.Thought {
				continue
			}
			if part.InlineData != nil {
				sources = append(sources, imageSource{Base64: part.InlineData.Data})
			}
			if part.Text != nil {
				caption.WriteString(*part.Text)
			}
		}
		if reason := candidate.FinishReason; len(sources) == 0 && reason != "" && reason != "STOP" {
			return nil, caption.String(), appError("error.geminiStopped", reason)
		}
	}
	if len(sources) == 0 {
		return nil, caption.String(), appError("image.empty")
	}
	return sources, caption.String(), nil
}

type generatedImage struct {
	attachment
	preview *image.RGBA
}

func (c *llmClient) generateImages(ctx context.Context, provider ProviderConfig, key string, user message) ([]generatedImage, string, error) {
	req, err := provider.imageRequest(ctx, key, user)
	if err != nil {
		return nil, "", err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		payload, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		return nil, "", appError("error.apiResponse", resp.StatusCode, strings.TrimSpace(string(payload)))
	}
	var result imageResponse
	reader := &io.LimitedReader{R: resp.Body, N: int64(base64.StdEncoding.EncodedLen(maxGeneratedBytes) + maxResourceBytes)}
	if err := json.NewDecoder(reader).Decode(&result); err != nil {
		if reader.N == 0 {
			return nil, "", appError("image.tooLarge")
		}
		return nil, "", appError("image.invalid")
	}
	sources, text, err := result.images()
	// Limit the number of remote fetches and preview textures even for
	// unusually small images.
	if len(sources) > 16 || len(text) > maxResourceBytes {
		return nil, "", appError("image.tooLarge")
	}
	if err != nil {
		return nil, text, err
	}
	var files []generatedImage
	remaining := maxGeneratedBytes
	for _, src := range sources {
		if ctx.Err() != nil {
			return nil, "", ctx.Err()
		}
		data, err := c.imageData(ctx, src, remaining)
		if err != nil {
			return files, text, err
		}
		remaining -= len(data)
		cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
		if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
			return files, text, appError("image.invalid")
		}
		if cfg.Width > 24_000_000/cfg.Height {
			return files, text, appError("image.tooLarge")
		}
		// A valid header alone does not guarantee a usable image. Decode
		// once on this worker and pass the preview to the render thread.
		preview := decodeThumbnail(data, true)
		if preview == nil {
			return files, text, appError("image.invalid")
		}
		id := rand.Text()
		file := attachment{
			Name: "image-" + id[:10] + "." + format, MIME: "image/" + format, Data: data,
			Image: true, ThumbURL: thumbPrefix + id,
		}
		files = append(files, generatedImage{file, preview})
	}
	return files, text, nil
}

func (c *llmClient) imageData(ctx context.Context, src imageSource, limit int) ([]byte, error) {
	if strings.HasPrefix(src.URL, "data:") {
		_, src.Base64, _ = strings.Cut(src.URL, ";base64,")
	}
	if src.Base64 != "" {
		if len(src.Base64) > base64.StdEncoding.EncodedLen(limit) {
			return nil, appError("image.tooLarge")
		}
		data, err := base64.StdEncoding.DecodeString(src.Base64)
		if err != nil {
			return nil, appError("image.invalid")
		}
		if len(data) > limit {
			return nil, appError("image.tooLarge")
		}
		return data, nil
	}
	// Fetch signed links while they are valid. Never forward API credentials
	// to the image host or persist the URL in a chat or an error.
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
	if err != nil || req.URL.User != nil || req.URL.Hostname() == "" || (req.URL.Scheme != "https" && req.URL.Scheme != "http") {
		return nil, appError("image.invalid")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, appError("image.downloadFailed")
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return nil, appError("image.downloadFailed")
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, int64(limit+1)))
	if err != nil {
		return nil, appError("image.downloadFailed")
	}
	if len(data) > limit {
		return nil, appError("image.tooLarge")
	}
	return data, nil
}
