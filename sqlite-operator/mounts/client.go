package mounts

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
)

type Client struct{ http *http.Client }

func NewClient() *Client { return NewClientAt(Socket) }

// NewClientAt calls the agent whose socket is at another path.
func NewClientAt(socket string) *Client {
	return &Client{http: &http.Client{
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
				return (&net.Dialer{}).DialContext(ctx, "unix", socket)
			},
			MaxResponseHeaderBytes: maxBody,
			DisableCompression:     true,
			DisableKeepAlives:      true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (c *Client) Mount(ctx context.Context, r MountRequest) (MountResponse, error) {
	var out MountResponse
	err := c.post(ctx, "/v1/mount", r.WaitForDataSeconds, r, &out)
	if err == nil && (out.DatabaseUID == "" || out.Directory == "") {
		err = errors.New("agent omitted databaseUID or directory")
	}
	return out, err
}

func (c *Client) Release(ctx context.Context, r ReleaseRequest) (ReleaseResponse, error) {
	// An absent count must never look like confirmation of all edits.
	var out struct {
		Unsent *int64 `json:"unsent"`
	}
	if err := c.post(ctx, "/v1/release", r.WaitSeconds, r, &out); err != nil {
		return ReleaseResponse{}, err
	}
	if out.Unsent == nil || *out.Unsent < 0 {
		return ReleaseResponse{}, errors.New("agent returned no valid unsent count")
	}
	return ReleaseResponse{*out.Unsent}, nil
}

func (c *Client) post(ctx context.Context, path string, seconds int64, in, out any) error {
	limit, err := budget(seconds)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	if len(body) > maxBody {
		return errors.New("mount request too large")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://unix"+path, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	data, err := io.ReadAll(io.LimitReader(res.Body, maxBody+1))
	if err != nil {
		return err
	}
	if len(data) > maxBody {
		return errors.New("mount response too large")
	}
	if res.StatusCode != http.StatusOK {
		var problem Error
		if json.Unmarshal(data, &problem) != nil || problem.Reason == "" {
			return fmt.Errorf("agent returned HTTP %d without a reason", res.StatusCode)
		}
		return &problem
	}
	return json.Unmarshal(data, out)
}
