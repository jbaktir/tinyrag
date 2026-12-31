// Package lambda handles AWS Lambda events for tinyrag and runs the Lambda
// runtime API loop. It uses the same query code as the HTTP server.
package lambda

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/jbaktir/tinyrag/internal/httpapi"
	"github.com/jbaktir/tinyrag/internal/index"
)

type gatewayResponse struct {
	StatusCode int               `json:"statusCode"`
	Headers    map[string]string `json:"headers"`
	Body       string            `json:"body"`
}

func gateway(status int, contentType string, payload []byte) []byte {
	raw, _ := json.Marshal(gatewayResponse{
		StatusCode: status,
		Headers:    map[string]string{"content-type": contentType},
		Body:       string(payload),
	})
	return raw
}

func errorJSON(message string) []byte {
	raw, _ := json.Marshal(map[string]string{"error": message})
	return raw
}

type apiEvent struct {
	Version         string `json:"version"`
	HTTPMethod      string `json:"httpMethod"`
	Path            string `json:"path"`
	RawPath         string `json:"rawPath"`
	Body            string `json:"body"`
	IsBase64Encoded bool   `json:"isBase64Encoded"`
	RequestContext  struct {
		HTTP struct {
			Method string `json:"method"`
			Path   string `json:"path"`
		} `json:"http"`
	} `json:"requestContext"`
}

// HandleInvoke handles one Lambda invoke payload. It accepts API Gateway HTTP
// API v2 and REST v1 events, and also a direct JSON event {"question": ...}.
func HandleInvoke(view *index.View, cfg httpapi.Config, event []byte) []byte {
	trimmed := bytes.TrimSpace(event)
	if len(trimmed) == 0 {
		return errorJSON("empty event")
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &fields); err != nil {
		return errorJSON("event is not valid JSON")
	}
	_, hasRequestContext := fields["requestContext"]
	_, hasVersion := fields["version"]
	_, hasMethod := fields["httpMethod"]
	if hasRequestContext || hasVersion || hasMethod {
		return handleHTTPEvent(view, cfg, trimmed)
	}
	// Direct invoke: {"question": "...", "use_graph": true}.
	_, hasQuestion := fields["question"]
	if hasQuestion {
		status, payload := httpapi.AskPayload(view, cfg, trimmed, true)
		if status != http.StatusOK {
			return payload
		}
		return payload
	}
	// Allow {"body": "{\"question\": ...}"} as a simple wrapper.
	if rawBody, ok := fields["body"]; ok {
		var body string
		if err := json.Unmarshal(rawBody, &body); err == nil && body != "" {
			status, payload := httpapi.AskPayload(view, cfg, []byte(body), true)
			if status != http.StatusOK {
				return payload
			}
			return payload
		}
	}
	return errorJSON("event has no question")
}

func handleHTTPEvent(view *index.View, cfg httpapi.Config, event []byte) []byte {
	var api apiEvent
	if err := json.Unmarshal(event, &api); err != nil {
		return gateway(http.StatusBadRequest, "application/json", errorJSON("event is not valid JSON"))
	}
	method := api.RequestContext.HTTP.Method
	path := api.RawPath
	if path == "" {
		path = api.RequestContext.HTTP.Path
	}
	if method == "" {
		method = api.HTTPMethod
	}
	if path == "" {
		path = api.Path
	}
	if method == "" {
		method = http.MethodGet
	}
	if path == "" {
		path = "/"
	}
	body := []byte(api.Body)
	if api.IsBase64Encoded && api.Body != "" {
		decoded, err := base64.StdEncoding.DecodeString(api.Body)
		if err != nil {
			return gateway(http.StatusBadRequest, "application/json", errorJSON("body is not valid base64"))
		}
		body = decoded
	}
	switch {
	case method == http.MethodGet && path == "/api/health":
		return gateway(http.StatusOK, "application/json", httpapi.HealthPayload(view, cfg))
	case (method == http.MethodGet || method == http.MethodHead) && path == "/":
		return gateway(http.StatusOK, "text/html; charset=utf-8", []byte(httpapi.IndexHTML))
	case method == http.MethodPost && (path == "/api/ask" || path == "/ask"):
		status, payload := httpapi.AskPayload(view, cfg, body, true)
		return gateway(status, "application/json", payload)
	case path == "/api/health" || path == "/" || path == "/api/ask" || path == "/ask":
		return gateway(http.StatusMethodNotAllowed, "application/json", errorJSON("method not allowed"))
	default:
		return gateway(http.StatusNotFound, "application/json", errorJSON("not found"))
	}
}

// Serve runs the Lambda custom runtime loop against AWS_LAMBDA_RUNTIME_API.
func Serve(view *index.View, cfg httpapi.Config) error {
	runtimeAPI := strings.TrimSpace(os.Getenv("AWS_LAMBDA_RUNTIME_API"))
	if runtimeAPI == "" {
		return fmt.Errorf("AWS_LAMBDA_RUNTIME_API is not set")
	}
	base := "http://" + runtimeAPI
	client := &http.Client{}
	for {
		request, err := http.NewRequest(http.MethodGet, base+"/2018-06-01/runtime/invocation/next", nil)
		if err != nil {
			return err
		}
		response, err := client.Do(request)
		if err != nil {
			return fmt.Errorf("runtime next failed: %w", err)
		}
		event, readErr := io.ReadAll(response.Body)
		response.Body.Close()
		if readErr != nil {
			return fmt.Errorf("runtime next body failed: %w", readErr)
		}
		requestID := response.Header.Get("Lambda-Runtime-Aws-Request-Id")
		if requestID == "" {
			return fmt.Errorf("runtime next response had no request id")
		}
		result := HandleInvoke(view, cfg, event)
		postURL := base + "/2018-06-01/runtime/invocation/" + requestID + "/response"
		if err := postRuntime(client, postURL, result); err != nil {
			errorURL := base + "/2018-06-01/runtime/invocation/" + requestID + "/error"
			_ = postRuntime(client, errorURL, errorJSON(err.Error()))
		}
	}
}

func postRuntime(client *http.Client, url string, payload []byte) error {
	request, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("runtime POST %s returned HTTP %d", url, response.StatusCode)
	}
	return nil
}
