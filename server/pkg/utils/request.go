package utils

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"time"
)

var defaultHTTPClient = &http.Client{
	Timeout: 10 * time.Second,
}

func HttpRequestGET(url string) (string, error) {
	rsp, err := defaultHTTPClient.Get(url)
	if err != nil {
		return "", err
	}
	defer rsp.Body.Close()

	if rsp.StatusCode < 200 || rsp.StatusCode >= 300 {
		return "", fmt.Errorf("unexpected status %s", rsp.Status)
	}

	buf, err := io.ReadAll(io.LimitReader(rsp.Body, 1<<20))
	if err != nil {
		return "", err
	}

	return string(bytes.TrimSpace(buf)), nil
}
