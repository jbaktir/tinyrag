// Package llm is a small blocking OpenAI-compatible client using net/http.
// It is optional: offline mode never calls it.
package llm

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jbaktir/tinyrag/internal/extract"
	"github.com/jbaktir/tinyrag/internal/textutil"
)

// DefaultBaseURL is the local OpenAI-compatible endpoint.
const DefaultBaseURL = "http://127.0.0.1:18020/v1"

// ErrUnauthorized marks an HTTP 401 reply from the model endpoint. Callers must
// report it instead of silently falling back to offline mode.
var ErrUnauthorized = errors.New("model endpoint returned HTTP 401 unauthorized")

// Stats counts model calls and tokens.
type Stats struct {
	Calls            int  `json:"calls"`
	PromptTokens     int  `json:"prompt_tokens"`
	CompletionTokens int  `json:"completion_tokens"`
	Estimated        bool `json:"estimated"`
}

// Reply is one chat completion result.
type Reply struct {
	Content          string
	Model            string
	PromptTokens     int
	CompletionTokens int
	Estimated        bool
	LatencyMs        float64
}

// Client talks to an OpenAI-compatible HTTP endpoint.
type Client struct {
	BaseURL string
	Model   string
	APIKey  string
	HTTP    *http.Client
	Stats   Stats
}

// New returns a client for baseURL. It reads the bearer key from VLLM_API_KEY.
func New(baseURL, model string) *Client {
	if strings.TrimSpace(baseURL) == "" {
		baseURL = DefaultBaseURL
	}
	return &Client{
		BaseURL: strings.TrimRight(baseURL, "/"),
		Model:   model,
		APIKey:  strings.TrimSpace(os.Getenv("VLLM_API_KEY")),
		HTTP:    &http.Client{Timeout: 120 * time.Second},
	}
}

func (c *Client) setAuth(request *http.Request) {
	if c.APIKey != "" {
		request.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
}

func statusError(action string, status int) error {
	if status == http.StatusUnauthorized {
		return fmt.Errorf("%w: %s (check VLLM_API_KEY)", ErrUnauthorized, action)
	}
	return fmt.Errorf("%s returned HTTP %d", action, status)
}

type modelsResponse struct {
	Data []struct {
		ID string `json:"id"`
	} `json:"data"`
}

// Check probes /models with the bearer key. It returns ErrUnauthorized on 401.
func (c *Client) Check() error {
	request, err := http.NewRequest(http.MethodGet, c.BaseURL+"/models", nil)
	if err != nil {
		return err
	}
	c.setAuth(request)
	response, err := c.HTTP.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized {
		return statusError("model list", response.StatusCode)
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("model list returned HTTP %d", response.StatusCode)
	}
	return nil
}

// Available reports whether the endpoint answers /models.
func (c *Client) Available() bool {
	return c.Check() == nil
}

// ResolveModel picks the configured model or the first listed model.
func (c *Client) ResolveModel() (string, error) {
	if c.Model != "" {
		return c.Model, nil
	}
	request, err := http.NewRequest(http.MethodGet, c.BaseURL+"/models", nil)
	if err != nil {
		return "", err
	}
	c.setAuth(request)
	response, err := c.HTTP.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return "", statusError("model list", response.StatusCode)
	}
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	if err != nil {
		return "", err
	}
	var parsed modelsResponse
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return "", fmt.Errorf("model list is not valid JSON: %w", err)
	}
	if len(parsed.Data) == 0 || parsed.Data[0].ID == "" {
		return "", errors.New("no models listed")
	}
	c.Model = parsed.Data[0].ID
	return c.Model, nil
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []chatMessage `json:"messages"`
	MaxTokens   int           `json:"max_tokens"`
	Temperature float64       `json:"temperature"`
}

type chatResponse struct {
	Model   string `json:"model"`
	Choices []struct {
		Message struct {
			Content string `json:"content"`
		} `json:"message"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
}

// Chat sends one system/user prompt and returns the reply.
func (c *Client) Chat(system, user string, maxTokens int) (Reply, error) {
	started := time.Now()
	if c.Model == "" {
		if _, err := c.ResolveModel(); err != nil {
			return Reply{}, err
		}
	}
	body := chatRequest{
		Model: c.Model,
		Messages: []chatMessage{
			{Role: "system", Content: system},
			{Role: "user", Content: user},
		},
		MaxTokens:   maxTokens,
		Temperature: 0.0,
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return Reply{}, err
	}
	request, err := http.NewRequest(http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(raw))
	if err != nil {
		return Reply{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	c.setAuth(request)
	response, err := c.HTTP.Do(request)
	if err != nil {
		return Reply{}, err
	}
	defer response.Body.Close()
	payload, err := io.ReadAll(io.LimitReader(response.Body, 4<<20))
	if err != nil {
		return Reply{}, err
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return Reply{}, statusError("chat", response.StatusCode)
	}
	var parsed chatResponse
	if err := json.Unmarshal(payload, &parsed); err != nil {
		return Reply{}, fmt.Errorf("chat reply is not valid JSON: %w", err)
	}
	content := ""
	if len(parsed.Choices) > 0 {
		content = parsed.Choices[0].Message.Content
	}
	reply := Reply{Content: content, Model: parsed.Model}
	if reply.Model == "" {
		reply.Model = c.Model
	}
	if parsed.Usage != nil {
		reply.PromptTokens = parsed.Usage.PromptTokens
		reply.CompletionTokens = parsed.Usage.CompletionTokens
	} else {
		reply.PromptTokens = textutil.EstimateTokens(system) + textutil.EstimateTokens(user)
		reply.CompletionTokens = textutil.EstimateTokens(content)
		reply.Estimated = true
	}
	reply.LatencyMs = float64(time.Since(started).Microseconds()) / 1000.0
	c.Stats.Calls++
	c.Stats.PromptTokens += reply.PromptTokens
	c.Stats.CompletionTokens += reply.CompletionTokens
	if reply.Estimated {
		c.Stats.Estimated = true
	}
	return reply, nil
}

// ExtractWithLLM extracts entities and relations with the model.
func ExtractWithLLM(text string, client *Client, maxTokens int) (extract.Result, error, *Reply) {
	reply, err := client.Chat(extract.ExtractSystem, "Text:\n"+text, maxTokens)
	if err != nil {
		return extract.Result{}, fmt.Errorf("llm call failed: %w", err), nil
	}
	result, parseErr := extract.ParseExtractionJSON(reply.Content)
	if len(result.Relations) > 0 {
		for i := range result.Relations {
			if result.Relations[i].Evidence == "" {
				evidence := text
				if len(evidence) > 160 {
					evidence = evidence[:160]
				}
				result.Relations[i].Evidence = evidence
			}
		}
	}
	return result, parseErr, &reply
}
