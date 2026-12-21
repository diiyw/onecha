package chat

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
)

// Host includes the path. Only HTTP interprets it as a URL on the network.
type useRequest struct {
	Schema  string            `json:"schema"`
	Host    string            `json:"host,omitempty"`
	Method  string            `json:"method,omitempty"`
	Payload json.RawMessage   `json:"payload,omitempty"`
	Headers map[string]string `json:"headers,omitempty"`

	legacy *url.URL
}

func useExample(schema, host, method string) string {
	data, _ := json.Marshal(useRequest{Schema: schema, Host: host, Method: method})
	return string(data)
}

// Keep URI calls from older conversations readable without advertising two formats.
func parseUse(args json.RawMessage) (useRequest, error) {
	var input struct {
		useRequest
		URI  *string `json:"uri"`
		Body *string `json:"body"`
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		return useRequest{}, err
	}
	req := input.useRequest
	if input.URI != nil {
		if req.Schema != "" || req.Host != "" || req.Payload != nil {
			return req, fmt.Errorf("uri 不能与 schema、host 或 payload 混用")
		}
		return req.parseLegacyURI(*input.URI, input.Body)
	}
	if input.Body != nil {
		return req, fmt.Errorf("请用 payload 传递请求体")
	}
	if req.Schema == "" {
		return req, fmt.Errorf("use 缺少 schema")
	}
	if req.Headers != nil && req.Schema != "http" && req.Schema != "https" {
		return req, fmt.Errorf("headers 只适用于 HTTP 请求")
	}
	if req.Host == "" && !(req.Schema == "fs" && req.Method == "patch") {
		return req, fmt.Errorf("use 缺少 host")
	}
	if len(req.Payload) > 0 && req.Payload[0] != '{' && req.Payload[0] != '"' {
		return req, fmt.Errorf("payload 需要对象或字符串")
	}
	return req, nil
}

func (req useRequest) parseLegacyURI(uri string, body *string) (useRequest, error) {
	u, err := url.Parse(uri)
	if err != nil {
		return req, err
	}
	if u.User != nil {
		return req, fmt.Errorf("URL 不接受用户信息")
	}
	req.legacy, req.Schema, req.Host = u, u.Scheme, u.Host
	if u.Scheme == "http" || u.Scheme == "https" {
		if body != nil {
			req.Payload, _ = json.Marshal(*body)
		}
		return req, nil
	}
	if req.Method != "" || body != nil || len(req.Headers) > 0 {
		return req, fmt.Errorf("请求选项只适用于 HTTP URL")
	}
	switch u.Scheme {
	case "fs":
		if strings.Contains(uri, "#") {
			return req, fmt.Errorf("fs 参数中的 # 请编码为 %%23")
		}
		req.Method, req.Host = u.Host, ""
	case "skill":
		if strings.Trim(u.Path, "/") != "" || u.RawQuery != "" {
			return req, fmt.Errorf("skill 只需要技能名称")
		}
	case "mcp", "plugin":
		req.Method = strings.TrimPrefix(u.Path, "/")
	}
	return req, nil
}

func (req useRequest) toolArguments(schema json.RawMessage) (json.RawMessage, error) {
	if req.legacy != nil {
		query, err := url.ParseQuery(req.legacy.RawQuery)
		if err != nil {
			return nil, err
		}
		return queryArguments(query, schema)
	}
	if req.Payload == nil {
		return json.RawMessage(`{}`), nil
	}
	if req.Payload[0] == '{' {
		return req.Payload, nil
	}
	// A bare string is shorthand only when the tool declares one input.
	var shape struct{ Properties map[string]json.RawMessage }
	if json.Unmarshal(schema, &shape) == nil && len(shape.Properties) == 1 {
		for key := range shape.Properties {
			return json.Marshal(map[string]json.RawMessage{key: req.Payload})
		}
	}
	return nil, fmt.Errorf("请按工具参数定义传入 payload 对象")
}

func (req useRequest) httpRequest() (*url.URL, map[string]string, error) {
	u := req.legacy
	if u == nil {
		var err error
		u, err = url.Parse(req.Schema + "://" + req.Host)
		if err != nil {
			return nil, nil, err
		}
	}
	if u.Hostname() == "" || u.User != nil || strings.HasSuffix(u.Host, ":") {
		return nil, nil, fmt.Errorf("host 需要不含协议前缀和用户信息的 HTTP 地址")
	}
	method, err := resourceHTTPMethod(req.Method)
	if err != nil {
		return nil, nil, err
	}
	flags := map[string]string{"method": method}
	for key, value := range req.Headers {
		flags["header:"+key] = value
	}
	if req.Payload == nil {
		return u, flags, nil
	}
	if method == "GET" && req.legacy == nil {
		query, err := httpQuery(req.Payload)
		if err != nil {
			return nil, nil, err
		}
		if query != "" {
			if u.RawQuery != "" {
				u.RawQuery += "&"
			}
			u.RawQuery += query
		}
	} else {
		body := string(req.Payload)
		if req.Payload[0] == '"' {
			if err := json.Unmarshal(req.Payload, &body); err != nil {
				return nil, nil, err
			}
		}
		flags["body"] = body
	}
	return u, flags, nil
}

func httpQuery(payload json.RawMessage) (string, error) {
	if payload[0] == '"' {
		var raw string
		if err := json.Unmarshal(payload, &raw); err != nil {
			return "", err
		}
		values, err := url.ParseQuery(strings.TrimPrefix(raw, "?"))
		return values.Encode(), err
	}
	var fields map[string]any
	dec := json.NewDecoder(bytes.NewReader(payload))
	dec.UseNumber()
	if err := dec.Decode(&fields); err != nil {
		return "", err
	}
	query := url.Values{}
	for key, value := range fields {
		items, ok := value.([]any)
		if !ok {
			items = []any{value}
		}
		for _, item := range items {
			switch item.(type) {
			case string, json.Number, bool:
				query.Add(key, fmt.Sprint(item))
			default:
				return "", fmt.Errorf("GET 参数 %s 需要字符串、数字、布尔值或其数组", key)
			}
		}
	}
	return query.Encode(), nil
}
