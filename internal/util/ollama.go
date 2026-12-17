package util

import (
	"bytes"
	b64 "encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"
)

func CreateOllamaGeneration(prompt OllamaGenerateRequest) (OllamaGenerateResponse, error) {

	data, err := json.Marshal(prompt)
	if err != nil {
		return OllamaGenerateResponse{}, err
	}
	// os.WriteFile("req.json", data, 0644)

	req, err := http.NewRequest("POST", fmt.Sprintf("https://%s", ConfigFile.OLLAMA_URL), bytes.NewBuffer(data))

	if err != nil {
		slog.Error("ollama request error", slog.Any("err", err))
		return OllamaGenerateResponse{}, err
	}
	req.Header.Add("Content-Type", "application/json")

	if err := setOllamaAuth(req); err != nil {
		slog.Error("ollama request error", slog.Any("err", err))
		return OllamaGenerateResponse{}, err
	}

	client := &http.Client{
		Timeout: 30 * time.Minute,
	}
	resp, err := client.Do(req)

	if err != nil {
		slog.Error("ollama request error", slog.Any("err", err))
		return OllamaGenerateResponse{}, err
	}

	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		slog.Error("ollama response could not be read",
			slog.String("status", resp.Status), slog.Any("err", err))
		return OllamaGenerateResponse{}, fmt.Errorf("ollama returned %s but the body could not be read: %w", resp.Status, err)
	}

	if resp.StatusCode != http.StatusOK {
		slog.Error("ollama request returned non-200",
			slog.String("status", resp.Status),
			slog.String("url", ConfigFile.OLLAMA_URL),
			slog.String("model", ConfigFile.OLLAMA_MODEL),
			slog.String("body", bodySnippet(body)))
		// The error used to be errors.New(string(body)) and nothing else, so a
		// status with an empty body — a 405 from the wrong path, a 502 from a
		// proxy — produced an error whose message was the empty string.
		// Anything that logged or stored it showed nothing at all.
		return OllamaGenerateResponse{}, fmt.Errorf("ollama returned %s for model %q at %s: %s",
			resp.Status, ConfigFile.OLLAMA_MODEL, ConfigFile.OLLAMA_URL, bodySnippet(body))
	}

	var r OllamaGenerateResponse
	if err := json.Unmarshal(body, &r); err != nil {
		slog.Error("ollama response was not a generation response",
			slog.Any("err", err), slog.String("body", bodySnippet(body)))
		return OllamaGenerateResponse{}, fmt.Errorf("ollama returned %s that is not a generation response: %w: %s",
			resp.Status, err, bodySnippet(body))
	}
	return r, nil
}

// ollamaBodyLimit caps how much of a response body is quoted into an error or a
// log line: enough for a proxy's HTML error page or a JSON error object to be
// recognisable, little enough that a stray large response does not fill the log
// or a database column.
const ollamaBodyLimit = 2048

// bodySnippet renders a response body for a human.
//
// An empty body is named rather than rendered as nothing, because "ollama
// returned 405 Method Not Allowed: " reads like the message got cut off, while
// an explicitly empty body is itself the useful fact.
func bodySnippet(body []byte) string {
	trimmed := strings.TrimSpace(string(body))
	if trimmed == "" {
		return "<empty body>"
	}
	if len(trimmed) > ollamaBodyLimit {
		// ToValidUTF8 because cutting at a byte offset can land inside a rune,
		// and a replacement character in a log line is just noise.
		return strings.ToValidUTF8(trimmed[:ollamaBodyLimit], "") +
			fmt.Sprintf("… (%d bytes total)", len(trimmed))
	}
	return trimmed
}

// setOllamaAuth applies the configured auth scheme to an Ollama request.
func setOllamaAuth(req *http.Request) error {
	switch ConfigFile.OLLAMA_AUTH_TYPE {
	case "basic":
		username, err := GetOllamaUsername()
		if err != nil {
			return err
		}
		password, err := GetOllamaPassword()
		if err != nil {
			return err
		}
		token := b64.StdEncoding.EncodeToString(fmt.Appendf(nil, "%s:%s", username, password))
		req.Header.Add("Authorization", fmt.Sprintf("Basic %s", token))
	case "api_key":
		token, err := GetOllamaAPIKey()
		if err != nil {
			return err
		}
		req.Header.Add("Authorization", fmt.Sprintf("Bearer %s", token))
	}
	return nil
}
