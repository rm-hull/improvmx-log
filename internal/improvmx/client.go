package improvmx

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/hashicorp/go-retryablehttp"
	"golang.org/x/time/rate"
)

type Client struct {
	apiKey      string
	baseURL     *url.URL
	httpClient  *http.Client
	retryClient *retryablehttp.Client
}

func NewClient(apiKey, baseURL string, limiter *rate.Limiter, onAttempt func(code string)) (*Client, error) {
	parsedURL, err := url.Parse(baseURL)
	if err != nil {
		return nil, fmt.Errorf("parse ImprovMX base URL: %w", err)
	}
	if (parsedURL.Scheme != "http" && parsedURL.Scheme != "https") || parsedURL.Host == "" {
		return nil, fmt.Errorf("invalid ImprovMX base URL %q", baseURL)
	}
	if limiter == nil {
		limiter = rate.NewLimiter(rate.Inf, 1)
	}

	httpClient := &http.Client{
		Timeout: 30 * time.Second,
		Transport: rateLimitedTransport{
			limiter: limiter,
			base:    http.DefaultTransport,
		},
	}
	retryClient := retryablehttp.NewClient()
	retryClient.HTTPClient = httpClient
	retryClient.Logger = quietLogger{}
	retryClient.RetryMax = 5
	retryClient.RetryWaitMin = 100 * time.Millisecond
	retryClient.RetryWaitMax = 2 * time.Second
	retryClient.CheckRetry = func(_ context.Context, response *http.Response, err error) (bool, error) {
		if err != nil {
			if onAttempt != nil {
				onAttempt("error")
			}
			return false, nil
		}
		return response != nil && (response.StatusCode == http.StatusTooManyRequests ||
			response.StatusCode >= 500 && response.StatusCode < 600), nil
	}
	retryClient.ResponseLogHook = func(_ retryablehttp.Logger, response *http.Response) {
		if onAttempt != nil && response != nil {
			onAttempt(strconv.Itoa(response.StatusCode))
		}
	}
	retryClient.ErrorHandler = func(response *http.Response, err error, _ int) (*http.Response, error) {
		if response != nil {
			return response, nil
		}
		return nil, err
	}

	return &Client{
		apiKey:      apiKey,
		baseURL:     parsedURL,
		httpClient:  httpClient,
		retryClient: retryClient,
	}, nil
}

func (c *Client) FetchPages(ctx context.Context, domain string, after *time.Time, yield func([]Log) error) error {
	if yield == nil {
		return errors.New("page callback is nil")
	}

	cursor := ""
	seenCursors := make(map[string]struct{})
	for {
		requestURL := c.requestURL(domain, after, cursor)
		request, err := retryablehttp.NewRequestWithContext(ctx, http.MethodGet, requestURL, nil)
		if err != nil {
			return fmt.Errorf("create ImprovMX request: %w", err)
		}
		request.SetBasicAuth("api", c.apiKey)
		request.Header.Set("Accept", "application/json")

		response, err := c.retryClient.Do(request)
		if err != nil {
			return fmt.Errorf("request ImprovMX logs: %w", redactedError{err: err, secret: c.apiKey})
		}
		if response.StatusCode != http.StatusOK {
			message, readErr := readErrorMessage(response.Body)
			_ = response.Body.Close()
			if readErr != nil {
				return fmt.Errorf("read ImprovMX error response: %s", c.redact(readErr.Error()))
			}
			return fmt.Errorf("ImprovMX API returned status %d: %s", response.StatusCode, c.redact(message))
		}

		var page struct {
			Logs       []Log  `json:"logs"`
			NextCursor string `json:"next_cursor"`
		}
		decodeErr := json.NewDecoder(io.LimitReader(response.Body, 10<<20)).Decode(&page)
		_ = response.Body.Close()
		if decodeErr != nil {
			return fmt.Errorf("decode ImprovMX response: %w", decodeErr)
		}
		if err := yield(page.Logs); err != nil {
			return fmt.Errorf("process ImprovMX logs page: %w", redactedError{err: err, secret: c.apiKey})
		}
		if page.NextCursor == "" {
			return nil
		}
		if _, ok := seenCursors[page.NextCursor]; ok {
			return fmt.Errorf("ImprovMX API repeated cursor %q", page.NextCursor)
		}
		seenCursors[page.NextCursor] = struct{}{}
		cursor = page.NextCursor
	}
}

func (c *Client) requestURL(domain string, after *time.Time, cursor string) string {
	endpoint := *c.baseURL
	basePath := strings.TrimRight(endpoint.Path, "/")
	baseEscapedPath := strings.TrimRight(endpoint.EscapedPath(), "/")
	endpoint.Path = basePath + "/domains/" + domain + "/logs"
	endpoint.RawPath = baseEscapedPath + "/domains/" + url.PathEscape(domain) + "/logs"
	query := url.Values{
		"limit": {"200"},
		"order": {"created_asc"},
	}
	if after != nil {
		query.Set("after", after.UTC().Format(time.RFC3339))
	}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	endpoint.RawQuery = query.Encode()
	endpoint.Fragment = ""
	return endpoint.String()
}

func (c *Client) redact(value string) string {
	if c.apiKey == "" {
		return value
	}
	return strings.ReplaceAll(value, c.apiKey, "[REDACTED]")
}

type redactedError struct {
	err    error
	secret string
}

func (e redactedError) Error() string {
	if e.secret == "" {
		return e.err.Error()
	}
	return strings.ReplaceAll(e.err.Error(), e.secret, "[REDACTED]")
}

func (e redactedError) Unwrap() error {
	return e.err
}

func readErrorMessage(body io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(body, 1<<20))
	if err != nil {
		return "", err
	}
	var response struct {
		Message string `json:"message"`
	}
	if err := json.Unmarshal(data, &response); err == nil && response.Message != "" {
		return response.Message, nil
	}
	message := strings.TrimSpace(string(data))
	if message == "" {
		return "unexpected empty response", nil
	}
	return message, nil
}

type rateLimitedTransport struct {
	limiter *rate.Limiter
	base    http.RoundTripper
}

func (t rateLimitedTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if err := t.limiter.Wait(request.Context()); err != nil {
		if contextErr := request.Context().Err(); contextErr != nil {
			return nil, contextErr
		}
		return nil, err
	}
	return t.base.RoundTrip(request)
}

type quietLogger struct{}

func (quietLogger) Printf(string, ...interface{}) {}
