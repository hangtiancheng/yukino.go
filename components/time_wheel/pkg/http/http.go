package http

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
)

type Client struct {
	core *http.Client
}

func NewClient() *Client {
	return &Client{
		core: http.DefaultClient,
	}
}

func (c *Client) JSONGet(ctx context.Context, url string, header, params map[string]string, resp any) error {
	return c.JSONDo(ctx, http.MethodGet, getCompleteURL(url, params), header, nil, resp)
}

func (c *Client) JSONPost(ctx context.Context, url string, header map[string]string, req, resp any) error {
	return c.JSONDo(ctx, http.MethodPost, url, header, req, resp)
}

func (c *Client) JSONDo(ctx context.Context, method, url string, header map[string]string, req, resp any) error {
	var reqReader io.Reader
	if req != nil {
		body, err := json.Marshal(req)
		if err != nil {
			return err
		}
		reqReader = bytes.NewReader(body)
	}

	request, err := http.NewRequestWithContext(ctx, method, url, reqReader)
	if err != nil {
		return err
	}

	if request.Header == nil {
		request.Header = make(http.Header)
	}
	for k, v := range header {
		request.Header.Add(k, v)
	}
	if request.Header.Get("Content-Type") == "" {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := c.core.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()

	if response.StatusCode < 200 || response.StatusCode >= 300 {
		return fmt.Errorf("invalid status: %d", response.StatusCode)
	}

	if resp == nil || response.StatusCode == http.StatusNoContent {
		return nil
	}

	respBody, err := io.ReadAll(http.MaxBytesReader(nil, response.Body, 1<<20))
	if err != nil {
		return err
	}

	return json.Unmarshal(respBody, resp)
}

func getCompleteURL(origin string, params map[string]string) string {
	if len(params) == 0 {
		return origin
	}
	u, err := url.Parse(origin)
	if err != nil {
		return origin
	}
	values := u.Query()
	for k, v := range params {
		values.Add(k, v)
	}

	u.RawQuery = values.Encode()
	return u.String()
}
