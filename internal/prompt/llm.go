package prompt

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"

	"teladeck/internal/schema"
)

type Image struct {
	Label string
	JPEG  []byte
}

var (
	errTruncated = schema.Errf("the reply was cut off; raise the maximum output tokens", "回复被截断，请调大最大输出长度")
	errRefused   = schema.Errf("the model declined this request", "模型拒绝了这个请求")
	errEmpty     = schema.Errf("the model returned no text", "模型没有返回内容")
)

// Redirects are refused so that an API key never follows one to another host.
var httpClient = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error {
	return errors.New("the LLM endpoint redirected; set its final URL")
}}

// stream sends one user turn and reports the reply as it arrives.
func stream(ctx context.Context, p Profile, system, user string, images []Image, emit func(string)) error {
	wrote := false
	out := func(t string) {
		if t != "" {
			wrote = true
			emit(t)
		}
	}
	var err error
	if p.Format == Anthropic {
		err = streamAnthropic(ctx, p, system, user, images, out)
	} else {
		err = streamOpenAI(ctx, p, system, user, images, out)
	}
	if err == nil && !wrote {
		return errEmpty
	}
	return err
}

func streamAnthropic(ctx context.Context, p Profile, system, user string, images []Image, emit func(string)) error {
	// Never pick up credentials or a base URL from the server's environment.
	opts := []option.RequestOption{option.WithoutEnvironmentDefaults(), option.WithHTTPClient(httpClient)}
	if p.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(strings.TrimSuffix(strings.TrimRight(p.BaseURL, "/"), "/v1")+"/"))
	}
	if p.APIKey != "" {
		// The documented header for API keys, which compatible servers expect.
		opts = append(opts, option.WithHeader("x-api-key", p.APIKey))
	}
	client := anthropic.NewClient(opts...)
	var content []anthropic.ContentBlockParamUnion
	for _, img := range images {
		content = append(content, anthropic.NewTextBlock(img.Label+":"),
			anthropic.NewImageBlockBase64("image/jpeg", b64(img.JPEG)))
	}
	content = append(content, anthropic.NewTextBlock(user))
	s := client.Messages.NewStreaming(ctx, anthropic.MessageNewParams{
		Model:     anthropic.Model(p.Model),
		MaxTokens: int64(p.MaxTokens),
		System:    []anthropic.TextBlockParam{{Text: system}},
		Messages:  []anthropic.MessageParam{anthropic.NewUserMessage(content...)},
	})
	defer s.Close()
	var stop anthropic.StopReason
	for s.Next() {
		switch ev := s.Current().AsAny().(type) {
		case anthropic.ContentBlockDeltaEvent:
			if d, ok := ev.Delta.AsAny().(anthropic.TextDelta); ok {
				emit(d.Text)
			}
		case anthropic.MessageDeltaEvent:
			stop = ev.Delta.StopReason
		}
	}
	if err := s.Err(); err != nil {
		return err
	}
	switch stop {
	case anthropic.StopReasonMaxTokens:
		return errTruncated
	case anthropic.StopReasonRefusal:
		return errRefused
	}
	return nil
}

// streamOpenAI speaks /chat/completions, which many compatible servers offer.
func streamOpenAI(ctx context.Context, p Profile, system, user string, images []Image, emit func(string)) error {
	base := strings.TrimRight(p.BaseURL, "/")
	if base == "" {
		base = "https://api.openai.com/v1"
	}
	var content any = user
	if len(images) > 0 {
		parts := []any{}
		for _, img := range images {
			parts = append(parts, map[string]any{"type": "text", "text": img.Label + ":"},
				map[string]any{"type": "image_url", "image_url": map[string]string{"url": "data:image/jpeg;base64," + b64(img.JPEG)}})
		}
		content = append(parts, map[string]any{"type": "text", "text": user})
	}
	send := func(limitKey string) (*http.Response, error) {
		body, err := json.Marshal(map[string]any{"model": p.Model, "stream": true, limitKey: p.MaxTokens,
			"messages": []any{map[string]any{"role": "system", "content": system}, map[string]any{"role": "user", "content": content}}})
		if err != nil {
			return nil, err
		}
		req, err := http.NewRequestWithContext(ctx, "POST", base+"/chat/completions", bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "teladeck")
		if p.APIKey != "" {
			req.Header.Set("Authorization", "Bearer "+p.APIKey)
		}
		return httpClient.Do(req)
	}
	res, err := send("max_tokens")
	if err != nil {
		return err
	}
	if res.StatusCode == http.StatusBadRequest {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		res.Body.Close()
		if !bytes.Contains(msg, []byte("max_completion_tokens")) {
			return schema.Errf("LLM error %s: %s", "大模型接口错误 %s：%s", res.Status, strings.TrimSpace(string(msg)))
		}
		if res, err = send("max_completion_tokens"); err != nil {
			return err
		}
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		msg, _ := io.ReadAll(io.LimitReader(res.Body, 4096))
		return schema.Errf("LLM error %s: %s", "大模型接口错误 %s：%s", res.Status, strings.TrimSpace(string(msg)))
	}
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	finish, done := "", false
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue
		}
		if data = strings.TrimSpace(data); data == "[DONE]" {
			done = true
			break
		}
		var chunk struct {
			Choices []struct {
				Delta        struct{ Content string }
				FinishReason string `json:"finish_reason"`
			}
			Error *struct{ Message string }
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			return err
		}
		if chunk.Error != nil {
			return errors.New(chunk.Error.Message)
		}
		for _, c := range chunk.Choices {
			emit(c.Delta.Content)
			if c.FinishReason != "" {
				finish = c.FinishReason
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	switch {
	case finish == "length":
		return errTruncated
	case finish == "content_filter":
		return errRefused
	case finish == "" && !done:
		return errors.New("the LLM connection closed before the reply finished")
	}
	return nil
}
