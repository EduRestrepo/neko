package http

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"github.com/go-chi/chi/v5"

	"github.com/m1k1o/neko/server/pkg/types"
	"github.com/m1k1o/neko/server/pkg/utils"
)

const (
	maxBatchBodyBytes = 1 << 20 // 1 MiB
	maxBatchRequests  = 32
)

type BatchRequest struct {
	Path   string          `json:"path"`
	Method string          `json:"method"`
	Body   json.RawMessage `json:"body,omitempty"`
}

type BatchResponse struct {
	Path   string          `json:"path"`
	Method string          `json:"method"`
	Body   json.RawMessage `json:"body,omitempty"`
	Status int             `json:"status"`
}

func (b *BatchResponse) Error(httpErr *utils.HTTPError) (err error) {
	b.Body, err = json.Marshal(httpErr)
	b.Status = httpErr.Code
	return
}

type batchHandler struct {
	Router          types.Router
	ServerPrefix    string
	PathPrefix      string
	Excluded        []string
	IsAuthenticated func(*http.Request) bool
}

func (b *batchHandler) Handle(w http.ResponseWriter, r *http.Request) error {
	if b.IsAuthenticated != nil && !b.IsAuthenticated(r) {
		return utils.HttpUnauthorized("authentication required")
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxBatchBodyBytes)

	var requests []BatchRequest
	if err := json.NewDecoder(r.Body).Decode(&requests); err != nil {
		return utils.HttpBadRequest("unable to parse batch request").WithInternalErr(err)
	}

	if len(requests) > maxBatchRequests {
		return utils.HttpBadRequest("too many requests in batch")
	}

	responses := make([]BatchResponse, len(requests))
	for i, request := range requests {
		res := BatchResponse{
			Path:   request.Path,
			Method: request.Method,
		}

		parsed, err := url.Parse(request.Path)
		if err != nil || parsed.Scheme != "" || parsed.Host != "" {
			res.Error(utils.HttpBadRequest("invalid request path"))
			responses[i] = res
			continue
		}

		if strings.Contains(parsed.Path, "..") {
			res.Error(utils.HttpBadRequest("this path is not allowed in batch requests"))
			responses[i] = res
			continue
		}

		cleanPath := path.Clean(parsed.Path)
		if cleanPath != b.PathPrefix && !strings.HasPrefix(cleanPath, b.PathPrefix+"/") {
			res.Error(utils.HttpBadRequest("this path is not allowed in batch requests"))
			responses[i] = res
			continue
		}

		if slices.Contains(b.Excluded, cleanPath) {
			res.Error(utils.HttpBadRequest("this path is excluded from batch requests"))
			responses[i] = res
			continue
		}

		targetURL := cleanPath
		if b.ServerPrefix != "" && b.ServerPrefix != "/" {
			targetURL = strings.TrimSuffix(b.ServerPrefix, "/") + cleanPath
		}
		if parsed.RawQuery != "" {
			targetURL += "?" + parsed.RawQuery
		}

		// prepare request with a fresh chi route context while preserving cancellation
		subCtx := context.WithValue(r.Context(), chi.RouteCtxKey, nil)
		req, err := http.NewRequestWithContext(subCtx, request.Method, targetURL, bytes.NewBuffer(request.Body))
		if err != nil {
			res.Error(utils.HttpBadRequest("invalid sub-request"))
			responses[i] = res
			continue
		}

		// copy headers
		for k, vv := range r.Header {
			for _, v := range vv {
				req.Header.Add(k, v)
			}
		}

		// execute request
		rr := newResponseRecorder()
		b.Router.ServeHTTP(rr, req)

		// read response
		body, err := io.ReadAll(rr.Body)
		if err != nil {
			return err
		}

		var rawBody json.RawMessage
		if len(bytes.TrimSpace(body)) > 0 {
			if json.Valid(body) {
				rawBody = body
			} else if encoded, marshalErr := json.Marshal(string(body)); marshalErr == nil {
				rawBody = encoded
			}
		}

		// write response
		responses[i] = BatchResponse{
			Path:   request.Path,
			Method: request.Method,
			Body:   rawBody,
			Status: rr.Code,
		}
	}

	return utils.HttpSuccess(w, responses)
}

type responseRecorder struct {
	Code      int
	HeaderMap http.Header
	Body      *bytes.Buffer
}

func newResponseRecorder() *responseRecorder {
	return &responseRecorder{
		Code:      http.StatusOK,
		HeaderMap: make(http.Header),
		Body:      new(bytes.Buffer),
	}
}

func (w *responseRecorder) Header() http.Header {
	return w.HeaderMap
}

func (w *responseRecorder) Write(b []byte) (int, error) {
	return w.Body.Write(b)
}

func (w *responseRecorder) WriteHeader(code int) {
	w.Code = code
}
