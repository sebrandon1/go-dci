//nolint:bodyclose // response bodies are closed centrally by decodeResponse
package lib

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	signerv4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/sebrandon1/go-toolbox/httpx"
	"github.com/sebrandon1/go-toolbox/retry"
)

const (
	// https://doc.distributed-ci.io/python-dciauth/#using-postman
	DCIURL          = "https://api.distributed-ci.io/api/v1"
	awsRegion       = "BHS3"
	serviceName     = "api"
	dateFormat      = "2006-01-02T15:04:05.999999"
	defaultPageSize = 100
	// SHA-256 of empty string for unsigned GET requests
	emptyStringSHA256 = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"

	// DefaultRequestTimeout is the HTTP request deadline used when none is set.
	DefaultRequestTimeout = 30 * time.Second
	// DefaultMaxRetries is the retry attempt count used when none is set.
	DefaultMaxRetries = 3

	// Default HTTP timeouts
	defaultTLSHandshakeTimeout = 5 * time.Second
	defaultDialTimeout         = 10 * time.Second
)

var (
	// ErrRecordCapReached is returned when a paginated query stops at
	// maxRecords while the server still has more data.
	ErrRecordCapReached = errors.New("record cap reached")

	// maxRecords caps how many records a single paginated query will fetch.
	// It is a var so tests can lower it; do not export it.
	maxRecords = 50000

	// UserAgent is sent on every request that does not set its own
	// User-Agent header. CLI builds set it to "go-dci/<version>" before
	// creating a client; library consumers may override it the same way.
	UserAgent = "go-dci"
)

type Client struct {
	BaseURL        string
	AccessKey      string
	SecretKey      string
	httpClient     *http.Client
	MaxRetries     int
	RequestTimeout time.Duration
	TLSTimeout     time.Duration
	DialTimeout    time.Duration

	// Verbose enables per-request debug logging.
	Verbose bool
	// LogWriter receives verbose logs; it defaults to os.Stderr.
	LogWriter io.Writer
}

func NewClient(accessKey, secretKey string) *Client {
	c := &Client{
		BaseURL:        DCIURL,
		AccessKey:      accessKey,
		SecretKey:      secretKey,
		MaxRetries:     DefaultMaxRetries,
		RequestTimeout: DefaultRequestTimeout,
		TLSTimeout:     defaultTLSHandshakeTimeout,
		DialTimeout:    defaultDialTimeout,
	}
	c.httpClient = httpx.NewHTTPClient(httpx.Options{
		Timeout:             c.RequestTimeout,
		DialTimeout:         c.DialTimeout,
		TLSHandshakeTimeout: c.TLSTimeout,
	})
	// httpx has no option for this one; keep the historical header timeout.
	if transport, ok := c.httpClient.Transport.(*http.Transport); ok {
		transport.ResponseHeaderTimeout = c.RequestTimeout
	}
	return c
}

// SetRequestTimeout updates the per-request deadline for subsequent requests.
// It updates the HTTP client timeout as well as the client field, because the
// transport deadlines are otherwise baked in at construction time.
func (c *Client) SetRequestTimeout(timeout time.Duration) {
	c.RequestTimeout = timeout
	if c.httpClient == nil {
		return
	}
	c.httpClient.Timeout = timeout
	if transport, ok := c.httpClient.Transport.(*http.Transport); ok {
		transport.ResponseHeaderTimeout = timeout
	}
}

// logf writes a verbose log line when Verbose is enabled.
func (c *Client) logf(format string, args ...any) {
	if !c.Verbose {
		return
	}
	w := c.LogWriter
	if w == nil {
		w = os.Stderr
	}
	_, _ = fmt.Fprintf(w, "[VERBOSE] "+format+"\n", args...)
}

// retryJitter spreads a backoff interval by +/-25%, matching the historical
// retry behavior.
func retryJitter(delay time.Duration) time.Duration {
	jitter := delay / 4
	if jitter <= 0 {
		return delay
	}
	// #nosec G404 -- randomness only spreads retries over time; it is not security-sensitive.
	return delay + time.Duration(rand.Int64N(int64(2*jitter))) - jitter
}

// responseWithStatus rebuilds a minimal response from a retry error so that
// decodeResponse can format the DCI error for the caller.
func responseWithStatus(statusCode int, body string) *http.Response {
	return &http.Response{
		StatusCode: statusCode,
		Body:       io.NopCloser(strings.NewReader(body)),
		Header:     make(http.Header),
	}
}

// RequestOption customizes a single request.
type RequestOption func(*requestOptions)

type requestOptions struct {
	headers map[string]string
}

// WithIfMatch sets the If-Match header, enabling optimistic concurrency
// control for update and delete requests. Pass the etag from the resource
// response; the API rejects the request when the resource has changed.
func WithIfMatch(etag string) RequestOption {
	return func(o *requestOptions) {
		if o.headers == nil {
			o.headers = make(map[string]string)
		}
		o.headers["If-Match"] = etag
	}
}

// requestHeaders applies opts and returns the headers they set.
func requestHeaders(opts []RequestOption) map[string]string {
	o := requestOptions{}
	for _, opt := range opts {
		opt(&o)
	}
	return o.headers
}

func (c *Client) doRequest(ctx context.Context, method, reqURL string, body []byte, headers map[string]string) (*http.Response, error) {
	var bodyReader io.Reader
	if body != nil {
		bodyReader = bytes.NewReader(body)
	}

	req, err := http.NewRequestWithContext(ctx, method, reqURL, bodyReader)
	if err != nil {
		return nil, err
	}

	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", UserAgent)
	}

	payloadHash := emptyStringSHA256
	if body != nil {
		hash := sha256.Sum256(body)
		payloadHash = hex.EncodeToString(hash[:])
	}

	if err := c.signRequest(req, payloadHash); err != nil {
		return nil, err
	}

	return c.doRetry(ctx, req)
}

// doRetry runs req under the shared retry policy and maps exhausted retryable
// statuses back into responses so callers keep the DCI-formatted error.
func (c *Client) doRetry(ctx context.Context, req *http.Request) (*http.Response, error) {
	method, reqURL := req.Method, req.URL.String()
	start := time.Now()
	resp, err := retry.Do(ctx, c.httpClient, req,
		retry.WithMaxAttempts(c.MaxRetries),
		retry.WithBaseDelay(time.Second),
		retry.WithHTTPMaxDelay(DefaultRequestTimeout),
		// Status responses are retried only for idempotent methods, matching
		// the historical policy.
		retry.WithRetryMethods(http.MethodGet, http.MethodDelete),
		// Transport errors were historically retried for every method, so
		// POST/PUT still get a retry when the connection drops.
		retry.WithTransportRetryMethods(
			http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut,
			http.MethodPatch, http.MethodDelete, http.MethodOptions,
		),
		retry.WithRetryStatus(func(statusCode int) bool {
			return statusCode >= http.StatusInternalServerError || statusCode == http.StatusTooManyRequests
		}),
		retry.WithJitter(retryJitter),
		retry.WithHTTPOnRetry(func(attempt int, retryErr error, delay time.Duration) {
			c.logf("retry %d for %s %s in %s: %v",
				attempt+1, method, reqURL, delay.Round(time.Millisecond), retryErr)
		}),
	)
	if err != nil {
		c.logf("%s %s -> error after %s: %v", method, reqURL, time.Since(start).Round(time.Millisecond), err)
		// retry.Do turns an exhausted retryable status into a typed error.
		// Restore the last response so callers keep the DCI-formatted error.
		var httpErr *httpx.HTTPError
		if errors.As(err, &httpErr) {
			return responseWithStatus(httpErr.StatusCode, httpErr.Body), nil
		}

		// An exhausted 429 surfaces as RateLimitError, which carries no
		// status code or body. Synthesize the response so decodeResponse
		// formats the rate-limit guidance.
		var rateLimitErr *httpx.RateLimitError
		if errors.As(err, &rateLimitErr) {
			return responseWithStatus(http.StatusTooManyRequests, ""), nil
		}
		return nil, err
	}
	c.logf("%s %s -> %d (%s)", method, reqURL, resp.StatusCode, time.Since(start).Round(time.Millisecond))
	return resp, nil
}

// decodeResponse closes resp.Body. For a status outside expected it returns a
// DCI-formatted error; otherwise it decodes the JSON body into out. A nil out
// discards the body.
func decodeResponse(resp *http.Response, out any, expected ...int) error {
	defer func() { _ = resp.Body.Close() }()

	for _, want := range expected {
		if resp.StatusCode == want {
			if out == nil {
				return nil
			}
			if err := httpx.DecodeJSON(resp.Body, out); err != nil {
				return fmt.Errorf("error decoding response: %w", err)
			}
			return nil
		}
	}

	body := httpx.ReadErrorBody(resp.Body, httpx.DefaultMaxErrorBodyBytes)
	return formatHTTPError(resp.StatusCode, []byte(body))
}

// doJSON is a convenience method for POST/PUT requests with a JSON body.
func (c *Client) doJSON(ctx context.Context, method, reqURL string, jsonBody []byte, opts ...RequestOption) (*http.Response, error) {
	headers := map[string]string{"Content-Type": "application/json"}
	for k, v := range requestHeaders(opts) {
		headers[k] = v
	}
	return c.doRequest(ctx, method, reqURL, jsonBody, headers)
}

// buildFilter creates a DCI API where clause filter for a single field.
// Returns empty string if value is empty.
func buildFilter(field, value string) string {
	if value == "" {
		return ""
	}
	return field + ":" + value
}

// paginatedURL builds a URL with limit, offset, sort, and optional where filters.
func paginatedURL(base string, limit, offset int, filters ...string) string {
	return paginatedURLWithQuery(base, limit, offset, "", filters...)
}

// paginatedURLWithQuery builds a list URL with exact where filters and an
// optional DCI query expression (for example an ilike substring match).
func paginatedURLWithQuery(base string, limit, offset int, query string, filters ...string) string {
	u, err := url.Parse(base)
	if err != nil {
		// Fallback: return base as-is if unparseable (should not happen)
		return base
	}

	q := u.Query()
	q.Set("limit", strconv.Itoa(limit))
	q.Set("offset", strconv.Itoa(offset))
	q.Set("sort", "-created_at")

	// DCI expects multiple filters as one comma-separated where parameter;
	// repeated where keys break the server's HMAC verification.
	var clauses []string
	for _, f := range filters {
		if f != "" {
			clauses = append(clauses, f)
		}
	}
	if len(clauses) > 0 {
		q.Set("where", strings.Join(clauses, ","))
	}
	if query != "" {
		q.Set("query", query)
	}

	u.RawQuery = q.Encode()
	return u.String()
}

// buildNameQuery returns a DCI ilike query for a case-insensitive substring
// match, or "" when name is empty. SQL wildcards in the user's input are
// escaped so they match literally.
func buildNameQuery(name string) string {
	if name == "" {
		return ""
	}
	escaped := strings.NewReplacer("%", "\\%", "_", "\\_").Replace(name)
	return fmt.Sprintf("ilike(name,%%%s%%)", escaped)
}

func resourceURL(base, resource, id string) string {
	return fmt.Sprintf("%s/%s/%s", base, resource, url.PathEscape(id))
}

func resourceSubURL(base, resource, id, subResource string) string {
	return fmt.Sprintf("%s/%s/%s/%s", base, resource, url.PathEscape(id), subResource)
}

// limitPage truncates an API page if it contains more records than requested.
func limitPage[T any](records []T, pageLimit int) []T {
	if len(records) > pageLimit {
		return records[:pageLimit]
	}
	return records
}

func requestedRecordLimit(limits []int) (int, error) {
	if len(limits) > 1 {
		return 0, fmt.Errorf("only one record limit may be specified")
	}
	if len(limits) == 0 {
		return 0, nil
	}
	if limits[0] <= 0 {
		return 0, fmt.Errorf("limit must be a positive integer")
	}
	return limits[0], nil
}

// paginate is a generic helper that handles the standard pagination loop.
func paginate[T any](ctx context.Context, fetch func(limit, offset int) (T, int, error), limits ...int) ([]T, error) {
	return paginateWithStop(ctx, fetch, nil, limits...)
}

func paginateUntil[T any](ctx context.Context, fetch func(limit, offset int) (T, int, error), shouldContinue func(page T) bool, limits ...int) ([]T, error) {
	return paginateWithStop(ctx, fetch, shouldContinue, limits...)
}

func paginateWithStop[T any](ctx context.Context, fetch func(limit, offset int) (T, int, error), shouldContinue func(page T) bool, limits ...int) ([]T, error) {
	maxItems, err := requestedRecordLimit(limits)
	if err != nil {
		return nil, err
	}

	var collection []T
	offset := 0
	itemsFetched := 0
	capReached := false

	for {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		pageLimit := defaultPageSize
		if maxItems > 0 && maxItems-itemsFetched < pageLimit {
			pageLimit = maxItems - itemsFetched
		}

		page, count, err := fetch(pageLimit, offset)
		if err != nil {
			return nil, err
		}

		collection = append(collection, page)
		itemsFetched += count

		if count < pageLimit || (maxItems > 0 && itemsFetched >= maxItems) {
			break
		}
		if shouldContinue != nil && !shouldContinue(page) {
			break
		}

		if offset >= maxRecords {
			capReached = true
			break
		}

		offset += pageLimit
	}

	if capReached {
		return collection, fmt.Errorf(
			"%w at %d records; narrow the query (filters, date range) or pass --limit",
			ErrRecordCapReached, maxRecords,
		)
	}

	return collection, nil
}

// GetIdentity retrieves the authenticated user/remoteci identity from the DCI API
func (c *Client) GetIdentity(ctx context.Context) (*IdentityResponse, error) {
	httpResponse, err := c.doRequest(ctx, http.MethodGet, c.BaseURL+"/identity", nil, nil)
	if err != nil {
		return nil, err
	}

	var identity IdentityResponse
	if err := decodeResponse(httpResponse, &identity, http.StatusOK); err != nil {
		return nil, err
	}

	return &identity, nil
}

// GetComponentTypes retrieves all component types from the DCI API with pagination
func (c *Client) GetComponentTypes(ctx context.Context, limits ...int) ([]ComponentTypesResponse, error) {
	return c.GetComponentTypesByName(ctx, "", limits...)
}

// GetComponentTypesByName retrieves component types filtered by name (empty string for all)
func (c *Client) GetComponentTypesByName(ctx context.Context, name string, limits ...int) ([]ComponentTypesResponse, error) {
	return paginate(ctx, func(pageLimit, offset int) (ComponentTypesResponse, int, error) {
		resp, err := c.fetchComponentTypes(ctx, name, pageLimit, offset)
		resp.ComponentTypes = limitPage(resp.ComponentTypes, pageLimit)
		return resp, len(resp.ComponentTypes), err
	}, limits...)
}

// fetchComponentTypes is an internal helper to fetch component types with optional name filtering
func (c *Client) fetchComponentTypes(ctx context.Context, name string, requestLimit, offset int) (ComponentTypesResponse, error) {
	filter := buildFilter("name", name)
	reqURL := paginatedURL(c.BaseURL+"/componenttypes", requestLimit, offset, filter)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return ComponentTypesResponse{}, err
	}

	var componentTypes ComponentTypesResponse
	if err := decodeResponse(httpResponse, &componentTypes, http.StatusOK); err != nil {
		return ComponentTypesResponse{}, err
	}

	return componentTypes, nil
}

// GetComponentType retrieves a single component type by ID from the DCI API
func (c *Client) GetComponentType(ctx context.Context, componentTypeID string) (*ComponentTypeResponse, error) {
	reqURL := resourceURL(c.BaseURL, "componenttypes", componentTypeID)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("error getting component type: %w", err)
	}

	var componentType ComponentTypeResponse
	if err := decodeResponse(httpResponse, &componentType, http.StatusOK); err != nil {
		return nil, err
	}

	return &componentType, nil
}

// CreateComponentType creates a new component type in DCI
func (c *Client) CreateComponentType(ctx context.Context, name string) (*ComponentTypeResponse, error) {
	reqBody := CreateComponentTypeRequest{
		Name: name,
	}

	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := fmt.Sprintf("%s/componenttypes", c.BaseURL)
	httpResponse, err := c.doJSON(ctx, http.MethodPost, reqURL, jsonBody)
	if err != nil {
		return nil, fmt.Errorf("error creating component type: %w", err)
	}

	var response ComponentTypeResponse
	if err := decodeResponse(httpResponse, &response, http.StatusCreated); err != nil {
		return nil, err
	}

	return &response, nil
}

// UpdateComponentType updates an existing component type in DCI
func (c *Client) UpdateComponentType(ctx context.Context, componentTypeID string, updates UpdateComponentTypeRequest, opts ...RequestOption) (*ComponentTypeResponse, error) {
	jsonBody, err := json.Marshal(updates)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := resourceURL(c.BaseURL, "componenttypes", componentTypeID)
	httpResponse, err := c.doJSON(ctx, http.MethodPut, reqURL, jsonBody, opts...)
	if err != nil {
		return nil, fmt.Errorf("error updating component type: %w", err)
	}

	var response ComponentTypeResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return nil, err
	}

	return &response, nil
}

// DeleteComponentType deletes a component type from DCI
func (c *Client) DeleteComponentType(ctx context.Context, componentTypeID string, opts ...RequestOption) error {
	reqURL := resourceURL(c.BaseURL, "componenttypes", componentTypeID)
	httpResponse, err := c.doRequest(ctx, http.MethodDelete, reqURL, nil, requestHeaders(opts))
	if err != nil {
		return fmt.Errorf("error deleting component type: %w", err)
	}

	return decodeResponse(httpResponse, nil, http.StatusNoContent, http.StatusOK)
}

func (c *Client) GetTopics(ctx context.Context, limits ...int) ([]TopicsResponse, error) {
	return c.GetTopicsByName(ctx, "", limits...)
}

// GetTopicsByName retrieves topics filtered by name (empty string for all)
func (c *Client) GetTopicsByName(ctx context.Context, name string, limits ...int) ([]TopicsResponse, error) {
	return paginate(ctx, func(pageLimit, offset int) (TopicsResponse, int, error) {
		resp, err := c.fetchTopics(ctx, name, pageLimit, offset)
		resp.Topics = limitPage(resp.Topics, pageLimit)
		return resp, len(resp.Topics), err
	}, limits...)
}

// fetchTopics is an internal helper to fetch topics with optional name filtering
func (c *Client) fetchTopics(ctx context.Context, name string, requestLimit, offset int) (TopicsResponse, error) {
	reqURL := paginatedURLWithQuery(c.BaseURL+"/topics", requestLimit, offset, buildNameQuery(name))
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return TopicsResponse{}, err
	}

	var topics TopicsResponse
	if err := decodeResponse(httpResponse, &topics, http.StatusOK); err != nil {
		return TopicsResponse{}, err
	}

	return topics, nil
}

// GetTopic retrieves a single topic by ID from the DCI API
func (c *Client) GetTopic(ctx context.Context, topicID string) (*TopicResponse, error) {
	reqURL := resourceURL(c.BaseURL, "topics", topicID)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("error getting topic: %w", err)
	}

	var topic TopicResponse
	if err := decodeResponse(httpResponse, &topic, http.StatusOK); err != nil {
		return nil, err
	}

	return &topic, nil
}

// CreateTopic creates a new topic in DCI
func (c *Client) CreateTopic(ctx context.Context, name, productID string, componentTypes []string) (*TopicResponse, error) {
	reqBody := CreateTopicRequest{
		Name:           name,
		ProductID:      productID,
		ComponentTypes: componentTypes,
	}

	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	httpResponse, err := c.doJSON(ctx, http.MethodPost, c.BaseURL+"/topics", jsonBody)
	if err != nil {
		return nil, fmt.Errorf("error creating topic: %w", err)
	}

	var response TopicResponse
	if err := decodeResponse(httpResponse, &response, http.StatusCreated); err != nil {
		return nil, err
	}

	return &response, nil
}

// UpdateTopic updates an existing topic in DCI
func (c *Client) UpdateTopic(ctx context.Context, topicID string, updates UpdateTopicRequest, opts ...RequestOption) (*TopicResponse, error) {
	jsonBody, err := json.Marshal(updates)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := resourceURL(c.BaseURL, "topics", topicID)
	httpResponse, err := c.doJSON(ctx, http.MethodPut, reqURL, jsonBody, opts...)
	if err != nil {
		return nil, fmt.Errorf("error updating topic: %w", err)
	}

	var response TopicResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return nil, err
	}

	return &response, nil
}

// DeleteTopic deletes a topic from DCI
func (c *Client) DeleteTopic(ctx context.Context, topicID string, opts ...RequestOption) error {
	reqURL := resourceURL(c.BaseURL, "topics", topicID)
	httpResponse, err := c.doRequest(ctx, http.MethodDelete, reqURL, nil, requestHeaders(opts))
	if err != nil {
		return fmt.Errorf("error deleting topic: %w", err)
	}

	return decodeResponse(httpResponse, nil, http.StatusNoContent, http.StatusOK)
}

// GetTopicComponents retrieves all components for a specific topic using the topic components endpoint
func (c *Client) GetTopicComponents(ctx context.Context, topicID string, limits ...int) ([]ComponentsResponse, error) {
	return paginate(ctx, func(pageLimit, offset int) (ComponentsResponse, int, error) {
		resp, err := c.fetchTopicComponents(ctx, topicID, pageLimit, offset)
		resp.Components = limitPage(resp.Components, pageLimit)
		return resp, len(resp.Components), err
	}, limits...)
}

// fetchTopicComponents is an internal helper to fetch components for a topic with pagination
func (c *Client) fetchTopicComponents(ctx context.Context, topicID string, requestLimit, offset int) (ComponentsResponse, error) {
	reqURL := paginatedURL(resourceSubURL(c.BaseURL, "topics", topicID, "components"), requestLimit, offset)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return ComponentsResponse{}, fmt.Errorf("error getting topic components: %w", err)
	}

	var components ComponentsResponse
	if err := decodeResponse(httpResponse, &components, http.StatusOK); err != nil {
		return ComponentsResponse{}, err
	}

	return components, nil
}

// JobFilter narrows a jobs query. Empty fields are omitted.
type JobFilter struct {
	Status     string
	TopicID    string
	Name       string
	RemoteciID string
}

func (c *Client) GetJobs(ctx context.Context, daysBackLimit int, limits ...int) ([]JobsResponse, error) {
	return c.GetJobsFilteredByAge(ctx, JobFilter{}, daysBackLimit, limits...)
}

func (c *Client) GetJobsByDate(ctx context.Context, startDate, endDate time.Time, limits ...int) ([]JobsResponse, error) {
	return c.GetJobsFilteredByDate(ctx, JobFilter{}, startDate, endDate, limits...)
}

// GetJobsFiltered retrieves the most recent jobs matching filter, with no
// time-window predicate.
func (c *Client) GetJobsFiltered(ctx context.Context, filter JobFilter, limits ...int) ([]JobsResponse, error) {
	return paginate(ctx, func(pageLimit, offset int) (JobsResponse, int, error) {
		resp, err := c.fetchJobsFiltered(ctx, filter, pageLimit, offset)
		resp.Jobs = limitPage(resp.Jobs, pageLimit)
		return resp, len(resp.Jobs), err
	}, limits...)
}

// GetJobsFilteredByAge retrieves jobs matching filter from the last
// daysBackLimit days.
func (c *Client) GetJobsFilteredByAge(ctx context.Context, filter JobFilter, daysBackLimit int, limits ...int) ([]JobsResponse, error) {
	responses, err := paginateUntil(ctx, func(pageLimit, offset int) (JobsResponse, int, error) {
		resp, err := c.fetchJobsFiltered(ctx, filter, pageLimit, offset)
		resp.Jobs = limitPage(resp.Jobs, pageLimit)
		return resp, len(resp.Jobs), err
	}, func(page JobsResponse) bool {
		for _, job := range page.Jobs {
			createdAt, err := time.Parse(dateFormat, job.CreatedAt)
			if err != nil {
				continue
			}
			if time.Since(createdAt).Hours() > float64(daysBackLimit*24) {
				return false
			}
		}
		return true
	}, limits...)
	if err != nil {
		return nil, err
	}

	// Server-side filters can make the first page contain matches older than
	// the window, so trim the boundary page instead of relying on sort order.
	cutoff := time.Now().Add(-time.Duration(daysBackLimit) * 24 * time.Hour)
	filterJobsByTime(responses, func(createdAt time.Time) bool {
		return !createdAt.Before(cutoff)
	})

	return responses, nil
}

// GetJobsFilteredByDate retrieves jobs matching filter in [startDate, endDate).
func (c *Client) GetJobsFilteredByDate(ctx context.Context, filter JobFilter, startDate, endDate time.Time, limits ...int) ([]JobsResponse, error) {
	responses, err := paginateUntil(ctx, func(pageLimit, offset int) (JobsResponse, int, error) {
		resp, err := c.fetchJobsFiltered(ctx, filter, pageLimit, offset)
		resp.Jobs = limitPage(resp.Jobs, pageLimit)
		return resp, len(resp.Jobs), err
	}, func(page JobsResponse) bool {
		// Jobs are sorted -created_at, so the first page holding a job older than
		// startDate marks the end of the requested window.
		for _, job := range page.Jobs {
			createdAt, err := time.Parse(dateFormat, job.CreatedAt)
			if err != nil {
				continue
			}
			if createdAt.Before(startDate) {
				return false
			}
		}
		return true
	}, limits...)
	if err != nil {
		return nil, err
	}

	filterJobsByTime(responses, func(createdAt time.Time) bool {
		return !createdAt.Before(startDate) && createdAt.Before(endDate)
	})

	return responses, nil
}

// filterJobsByTime keeps jobs whose parsed creation time satisfies keep.
// Jobs with unparseable timestamps are kept rather than silently dropped.
func filterJobsByTime(responses []JobsResponse, keep func(time.Time) bool) {
	for i := range responses {
		inRange := make([]Job, 0, len(responses[i].Jobs))
		for _, job := range responses[i].Jobs {
			createdAt, err := time.Parse(dateFormat, job.CreatedAt)
			if err != nil || keep(createdAt) {
				inRange = append(inRange, job)
			}
		}
		responses[i].Jobs = inRange
	}
}

// GetJob retrieves a single job by ID from the DCI API
func (c *Client) GetJob(ctx context.Context, jobID string) (*JobResponse, error) {
	reqURL := resourceURL(c.BaseURL, "jobs", jobID)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("error getting job: %w", err)
	}

	var job JobResponse
	if err := decodeResponse(httpResponse, &job, http.StatusOK); err != nil {
		return nil, err
	}

	return &job, nil
}

// UpdateJob updates an existing job in DCI
func (c *Client) UpdateJob(ctx context.Context, jobID string, updates UpdateJobRequest, opts ...RequestOption) (*JobResponse, error) {
	jsonBody, err := json.Marshal(updates)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := resourceURL(c.BaseURL, "jobs", jobID)
	httpResponse, err := c.doJSON(ctx, http.MethodPut, reqURL, jsonBody, opts...)
	if err != nil {
		return nil, fmt.Errorf("error updating job: %w", err)
	}

	var response JobResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return nil, err
	}

	return &response, nil
}

// DeleteJob deletes a job from DCI
func (c *Client) DeleteJob(ctx context.Context, jobID string, opts ...RequestOption) error {
	reqURL := resourceURL(c.BaseURL, "jobs", jobID)
	httpResponse, err := c.doRequest(ctx, http.MethodDelete, reqURL, nil, requestHeaders(opts))
	if err != nil {
		return fmt.Errorf("error deleting job: %w", err)
	}

	return decodeResponse(httpResponse, nil, http.StatusNoContent, http.StatusOK)
}

// ScheduleJob schedules a job with auto-selected components for a topic
func (c *Client) ScheduleJob(ctx context.Context, topicID string) (*CreateJobResponse, error) {
	reqBody := ScheduleJobRequest{
		TopicID: topicID,
	}

	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := fmt.Sprintf("%s/jobs/schedule", c.BaseURL)
	httpResponse, err := c.doJSON(ctx, http.MethodPost, reqURL, jsonBody)
	if err != nil {
		return nil, fmt.Errorf("error scheduling job: %w", err)
	}

	var response CreateJobResponse
	if err := decodeResponse(httpResponse, &response, http.StatusCreated); err != nil {
		return nil, err
	}

	return &response, nil
}

// GetJobFiles retrieves all files for a specific job, following pagination.
// Unlike the other paginated getters it merges the pages into a single
// response, which keeps its original single-response signature.
func (c *Client) GetJobFiles(ctx context.Context, jobID string) (*FilesResponse, error) {
	pages, err := paginate(ctx, func(pageLimit, offset int) (FilesResponse, int, error) {
		resp, err := c.fetchJobFiles(ctx, jobID, pageLimit, offset)
		if err != nil {
			return FilesResponse{}, 0, err
		}
		resp.Files = limitPage(resp.Files, pageLimit)
		return resp, len(resp.Files), nil
	})
	if err != nil {
		return nil, fmt.Errorf("error getting job files: %w", err)
	}

	response := FilesResponse{Meta: pages[0].Meta}
	for _, page := range pages {
		response.Files = append(response.Files, page.Files...)
	}

	return &response, nil
}

func (c *Client) fetchJobFiles(ctx context.Context, jobID string, requestLimit, offset int) (FilesResponse, error) {
	reqURL := paginatedURL(resourceSubURL(c.BaseURL, "jobs", jobID, "files"), requestLimit, offset)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return FilesResponse{}, err
	}

	var response FilesResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return FilesResponse{}, err
	}

	return response, nil
}

func (c *Client) fetchJobs(ctx context.Context, requestLimit, offset int) (JobsResponse, error) {
	return c.fetchJobsFiltered(ctx, JobFilter{}, requestLimit, offset)
}

func (c *Client) fetchJobsFiltered(ctx context.Context, filter JobFilter, requestLimit, offset int) (JobsResponse, error) {
	filters := []string{
		buildFilter("status", filter.Status),
		buildFilter("topic_id", filter.TopicID),
		buildFilter("remoteci_id", filter.RemoteciID),
	}
	reqURL := paginatedURLWithQuery(c.BaseURL+"/jobs", requestLimit, offset, buildNameQuery(filter.Name), filters...)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return JobsResponse{}, err
	}

	var jobs JobsResponse
	if err := decodeResponse(httpResponse, &jobs, http.StatusOK); err != nil {
		return JobsResponse{}, err
	}

	return jobs, nil
}

// GetComponents retrieves all components from the DCI API with pagination
func (c *Client) GetComponents(ctx context.Context, limits ...int) ([]ComponentsResponse, error) {
	return c.GetComponentsFiltered(ctx, "", "", "", limits...)
}

// GetComponentsByTopicID retrieves components filtered by topic ID (empty string for all)
func (c *Client) GetComponentsByTopicID(ctx context.Context, topicID string, limits ...int) ([]ComponentsResponse, error) {
	return c.GetComponentsFiltered(ctx, topicID, "", "", limits...)
}

// GetComponentsFiltered retrieves components with optional filters for topic, type, and name
func (c *Client) GetComponentsFiltered(ctx context.Context, topicID, componentType, name string, limits ...int) ([]ComponentsResponse, error) {
	return paginate(ctx, func(pageLimit, offset int) (ComponentsResponse, int, error) {
		resp, err := c.fetchComponents(ctx, topicID, componentType, name, pageLimit, offset)
		resp.Components = limitPage(resp.Components, pageLimit)
		return resp, len(resp.Components), err
	}, limits...)
}

// GetComponent retrieves a single component by ID from the DCI API
func (c *Client) GetComponent(ctx context.Context, componentID string) (*ComponentResponse, error) {
	reqURL := resourceURL(c.BaseURL, "components", componentID)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("error getting component: %w", err)
	}

	var component ComponentResponse
	if err := decodeResponse(httpResponse, &component, http.StatusOK); err != nil {
		return nil, err
	}

	return &component, nil
}

// CreateComponent creates a new component in DCI
func (c *Client) CreateComponent(ctx context.Context, name, componentType, topicID, version string) (*ComponentResponse, error) {
	reqBody := CreateComponentRequest{
		Name:    name,
		Type:    componentType,
		TopicID: topicID,
		Version: version,
	}

	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := fmt.Sprintf("%s/components", c.BaseURL)
	httpResponse, err := c.doJSON(ctx, http.MethodPost, reqURL, jsonBody)
	if err != nil {
		return nil, fmt.Errorf("error creating component: %w", err)
	}

	var response ComponentResponse
	if err := decodeResponse(httpResponse, &response, http.StatusCreated); err != nil {
		return nil, err
	}

	return &response, nil
}

// UpdateComponent updates an existing component in DCI
func (c *Client) UpdateComponent(ctx context.Context, componentID string, updates UpdateComponentRequest, opts ...RequestOption) (*ComponentResponse, error) {
	jsonBody, err := json.Marshal(updates)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := resourceURL(c.BaseURL, "components", componentID)
	httpResponse, err := c.doJSON(ctx, http.MethodPut, reqURL, jsonBody, opts...)
	if err != nil {
		return nil, fmt.Errorf("error updating component: %w", err)
	}

	var response ComponentResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return nil, err
	}

	return &response, nil
}

// DeleteComponent deletes a component from DCI
func (c *Client) DeleteComponent(ctx context.Context, componentID string, opts ...RequestOption) error {
	reqURL := resourceURL(c.BaseURL, "components", componentID)
	httpResponse, err := c.doRequest(ctx, http.MethodDelete, reqURL, nil, requestHeaders(opts))
	if err != nil {
		return fmt.Errorf("error deleting component: %w", err)
	}

	return decodeResponse(httpResponse, nil, http.StatusNoContent, http.StatusOK)
}

// fetchComponents is an internal helper to fetch components with optional filtering
func (c *Client) fetchComponents(ctx context.Context, topicID, componentType, name string, requestLimit, offset int) (ComponentsResponse, error) {
	filters := []string{
		buildFilter("topic_id", topicID),
		buildFilter("type", componentType),
	}

	reqURL := paginatedURLWithQuery(c.BaseURL+"/components", requestLimit, offset, buildNameQuery(name), filters...)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return ComponentsResponse{}, err
	}

	var components ComponentsResponse
	if err := decodeResponse(httpResponse, &components, http.StatusOK); err != nil {
		return ComponentsResponse{}, err
	}

	return components, nil
}

// CreateJob creates a new job in DCI
func (c *Client) CreateJob(ctx context.Context, topicID string, componentIDs []string, comment string) (*CreateJobResponse, error) {
	reqBody := CreateJobRequest{
		TopicID:    topicID,
		Components: componentIDs,
		Comment:    comment,
	}

	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	httpResponse, err := c.doJSON(ctx, http.MethodPost, c.BaseURL+"/jobs", jsonBody)
	if err != nil {
		return nil, fmt.Errorf("error creating job: %w", err)
	}

	var response CreateJobResponse
	if err := decodeResponse(httpResponse, &response, http.StatusCreated); err != nil {
		return nil, err
	}

	return &response, nil
}

// UpdateJobState updates the state of a job (pre-run, running, success, failure, etc.)
func (c *Client) UpdateJobState(ctx context.Context, jobID string, status JobState, comment string) (*JobStateResponse, error) {
	reqBody := UpdateJobStateRequest{
		JobID:   jobID,
		Status:  string(status),
		Comment: comment,
	}

	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := fmt.Sprintf("%s/jobstates", c.BaseURL)
	httpResponse, err := c.doJSON(ctx, http.MethodPost, reqURL, jsonBody)
	if err != nil {
		return nil, fmt.Errorf("error updating job state: %w", err)
	}

	var response JobStateResponse
	if err := decodeResponse(httpResponse, &response, http.StatusCreated); err != nil {
		return nil, err
	}

	return &response, nil
}

// GetJobStates retrieves job states, optionally filtered by job ID
// fetchJobStates is an internal helper to fetch a job's state transitions.
// The collection endpoint (GET /jobstates) is not supported by the DCI API;
// states are exposed as a job subresource.
func (c *Client) fetchJobStates(ctx context.Context, jobID string, requestLimit, offset int) (JobStatesResponse, error) {
	reqURL := paginatedURL(resourceSubURL(c.BaseURL, "jobs", jobID, "jobstates"), requestLimit, offset)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return JobStatesResponse{}, err
	}

	var response JobStatesResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return JobStatesResponse{}, err
	}

	return response, nil
}

// GetJobStates retrieves state transitions for a job with pagination support.
func (c *Client) GetJobStates(ctx context.Context, jobID string, limits ...int) ([]JobStatesResponse, error) {
	if jobID == "" {
		return nil, fmt.Errorf("job ID is required")
	}
	return paginate(ctx, func(pageLimit, offset int) (JobStatesResponse, int, error) {
		resp, err := c.fetchJobStates(ctx, jobID, pageLimit, offset)
		if err != nil {
			return JobStatesResponse{}, 0, err
		}
		resp.JobStates = limitPage(resp.JobStates, pageLimit)
		return resp, len(resp.JobStates), nil
	}, limits...)
}

// signRequest applies AWS SigV4 to req using precomputed-payload-hash.
func (c *Client) signRequest(req *http.Request, payloadHash string) error {
	signer := signerv4.NewSigner()
	creds := aws.Credentials{AccessKeyID: c.AccessKey, SecretAccessKey: c.SecretKey}
	return signer.SignHTTP(req.Context(), creds, req, payloadHash, serviceName, awsRegion, time.Now())
}

// GetFile downloads a file's content by ID from DCI. The /files/{id}
// endpoint only returns metadata; the bytes come from /files/{id}/content.
// It buffers the whole file in memory; use GetFileTo to stream it instead.
func (c *Client) GetFile(ctx context.Context, fileID string) ([]byte, string, error) {
	var buf bytes.Buffer
	contentType, _, err := c.GetFileTo(ctx, fileID, &buf)
	if err != nil {
		return nil, "", err
	}
	return buf.Bytes(), contentType, nil
}

// GetFileTo streams a file's content by ID from DCI into w without buffering
// it in memory. It returns the response Content-Type and the bytes written.
func (c *Client) GetFileTo(ctx context.Context, fileID string, w io.Writer) (string, int64, error) {
	reqURL := resourceSubURL(c.BaseURL, "files", fileID, "content")
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return "", 0, fmt.Errorf("error getting file: %w", err)
	}

	defer func() { _ = httpResponse.Body.Close() }()

	if httpResponse.StatusCode != http.StatusOK {
		body := []byte(httpx.ReadErrorBody(httpResponse.Body, httpx.DefaultMaxErrorBodyBytes))
		return "", 0, formatHTTPError(httpResponse.StatusCode, body)
	}

	written, err := io.Copy(w, httpResponse.Body)
	if err != nil {
		return "", written, fmt.Errorf("error reading file content: %w", err)
	}

	return httpResponse.Header.Get("Content-Type"), written, nil
}

// DeleteFile deletes a file from DCI
func (c *Client) DeleteFile(ctx context.Context, fileID string, opts ...RequestOption) error {
	reqURL := resourceURL(c.BaseURL, "files", fileID)
	httpResponse, err := c.doRequest(ctx, http.MethodDelete, reqURL, nil, requestHeaders(opts))
	if err != nil {
		return fmt.Errorf("error deleting file: %w", err)
	}

	return decodeResponse(httpResponse, nil, http.StatusNoContent, http.StatusOK)
}

// UploadFile uploads a file (e.g., test results) to a job in DCI. The file is
// hashed in a first streaming pass and then streamed from disk, so its size is
// not bounded by memory. GetBody reopens the file for each retry, so the
// request keeps the client's retry policy without buffering the body.
func (c *Client) UploadFile(ctx context.Context, jobID, filePath, mimeType string) (*UploadFileResponse, error) {
	// #nosec G304 -- filePath is explicitly supplied by the local caller as the file to upload.
	file, err := os.Open(filePath)
	if err != nil {
		return nil, fmt.Errorf("error reading file: %w", err)
	}
	defer func() { _ = file.Close() }()

	hash := sha256.New()
	size, err := io.Copy(hash, file)
	if err != nil {
		return nil, fmt.Errorf("error reading file: %w", err)
	}
	if _, err := file.Seek(0, io.SeekStart); err != nil {
		return nil, fmt.Errorf("error rewinding file: %w", err)
	}

	headers := map[string]string{
		"DCI-JOB-ID":   jobID,
		"DCI-NAME":     filepath.Base(filePath),
		"DCI-MIME":     mimeType,
		"Content-Type": "application/octet-stream",
	}

	// #nosec G304 -- filePath is the file supplied to UploadFile.
	reopen := func() (io.ReadCloser, error) { return os.Open(filePath) }

	return c.uploadStream(ctx, c.BaseURL+"/files", file, size, hex.EncodeToString(hash.Sum(nil)), reopen, headers)
}

// uploadStream sends a replayable body under the shared retry policy. reopen
// must return a fresh reader positioned at the start of the payload.
func (c *Client) uploadStream(ctx context.Context, reqURL string, body io.ReadCloser, contentLength int64, payloadHash string, reopen func() (io.ReadCloser, error), headers map[string]string) (*UploadFileResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, reqURL, body)
	if err != nil {
		return nil, fmt.Errorf("error building file upload request: %w", err)
	}
	req.ContentLength = contentLength
	req.GetBody = reopen
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if req.Header.Get("User-Agent") == "" {
		req.Header.Set("User-Agent", UserAgent)
	}
	if err := c.signRequest(req, payloadHash); err != nil {
		return nil, fmt.Errorf("error signing file upload request: %w", err)
	}

	httpResponse, err := c.doRetry(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("error uploading file: %w", err)
	}

	var response UploadFileResponse
	if err := decodeResponse(httpResponse, &response, http.StatusCreated); err != nil {
		return nil, err
	}

	return &response, nil
}

// UploadFileContent uploads file content directly (without reading from disk) to a job in DCI
func (c *Client) UploadFileContent(ctx context.Context, jobID, fileName, mimeType string, content []byte) (*UploadFileResponse, error) {
	return c.uploadFileContent(ctx, c.BaseURL+"/files", content, jobID, fileName, mimeType)
}

// uploadFileContent is the shared implementation for file uploads
func (c *Client) uploadFileContent(ctx context.Context, reqURL string, content []byte, jobID, fileName, mimeType string) (*UploadFileResponse, error) {
	headers := map[string]string{
		"DCI-JOB-ID":   jobID,
		"DCI-NAME":     fileName,
		"DCI-MIME":     mimeType,
		"Content-Type": "application/octet-stream",
	}

	httpResponse, err := c.doRequest(ctx, http.MethodPost, reqURL, content, headers)
	if err != nil {
		return nil, fmt.Errorf("error uploading file: %w", err)
	}

	var response UploadFileResponse
	if err := decodeResponse(httpResponse, &response, http.StatusCreated); err != nil {
		return nil, err
	}

	return &response, nil
}

// GetRemoteCIs retrieves all remote CIs from DCI
func (c *Client) GetRemoteCIs(ctx context.Context, limits ...int) ([]RemoteCIsResponse, error) {
	return c.GetRemoteCIsByName(ctx, "", limits...)
}

// GetRemoteCIsByName retrieves remote CIs filtered by name (empty string for all)
func (c *Client) GetRemoteCIsByName(ctx context.Context, name string, limits ...int) ([]RemoteCIsResponse, error) {
	return paginate(ctx, func(pageLimit, offset int) (RemoteCIsResponse, int, error) {
		resp, err := c.fetchRemoteCIs(ctx, name, pageLimit, offset)
		resp.RemoteCIs = limitPage(resp.RemoteCIs, pageLimit)
		return resp, len(resp.RemoteCIs), err
	}, limits...)
}

func (c *Client) fetchRemoteCIs(ctx context.Context, name string, requestLimit, offset int) (RemoteCIsResponse, error) {
	reqURL := paginatedURLWithQuery(c.BaseURL+"/remotecis", requestLimit, offset, buildNameQuery(name))
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return RemoteCIsResponse{}, fmt.Errorf("error getting remote CIs: %w", err)
	}

	var response RemoteCIsResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return RemoteCIsResponse{}, err
	}

	return response, nil
}

// GetRemoteCI retrieves a specific remote CI by ID
func (c *Client) GetRemoteCI(ctx context.Context, remoteciID string) (*RemoteCIResponse, error) {
	reqURL := resourceURL(c.BaseURL, "remotecis", remoteciID)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("error getting remote CI: %w", err)
	}

	var response RemoteCIResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return nil, err
	}

	return &response, nil
}

// CreateRemoteCI creates a new remote CI in DCI
func (c *Client) CreateRemoteCI(ctx context.Context, name, teamID string) (*RemoteCIResponse, error) {
	reqBody := CreateRemoteCIRequest{
		Name:   name,
		TeamID: teamID,
	}

	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := fmt.Sprintf("%s/remotecis", c.BaseURL)
	httpResponse, err := c.doJSON(ctx, http.MethodPost, reqURL, jsonBody)
	if err != nil {
		return nil, fmt.Errorf("error creating remote CI: %w", err)
	}

	var response RemoteCIResponse
	if err := decodeResponse(httpResponse, &response, http.StatusCreated); err != nil {
		return nil, err
	}

	return &response, nil
}

// UpdateRemoteCI updates an existing remote CI in DCI
func (c *Client) UpdateRemoteCI(ctx context.Context, remoteciID string, updates UpdateRemoteCIRequest, opts ...RequestOption) (*RemoteCIResponse, error) {
	jsonBody, err := json.Marshal(updates)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := resourceURL(c.BaseURL, "remotecis", remoteciID)
	httpResponse, err := c.doJSON(ctx, http.MethodPut, reqURL, jsonBody, opts...)
	if err != nil {
		return nil, fmt.Errorf("error updating remote CI: %w", err)
	}

	var response RemoteCIResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return nil, err
	}

	return &response, nil
}

// DeleteRemoteCI deletes a remote CI from DCI
func (c *Client) DeleteRemoteCI(ctx context.Context, remoteciID string, opts ...RequestOption) error {
	reqURL := resourceURL(c.BaseURL, "remotecis", remoteciID)
	httpResponse, err := c.doRequest(ctx, http.MethodDelete, reqURL, nil, requestHeaders(opts))
	if err != nil {
		return fmt.Errorf("error deleting remote CI: %w", err)
	}

	return decodeResponse(httpResponse, nil, http.StatusNoContent, http.StatusOK)
}

// GetTeams retrieves all teams from DCI
func (c *Client) GetTeams(ctx context.Context, limits ...int) ([]TeamsResponse, error) {
	return c.GetTeamsFiltered(ctx, "", limits...)
}

// GetTeamsFiltered retrieves teams with optional name filter
func (c *Client) GetTeamsFiltered(ctx context.Context, name string, limits ...int) ([]TeamsResponse, error) {
	return paginate(ctx, func(pageLimit, offset int) (TeamsResponse, int, error) {
		resp, err := c.fetchTeams(ctx, name, pageLimit, offset)
		resp.Teams = limitPage(resp.Teams, pageLimit)
		return resp, len(resp.Teams), err
	}, limits...)
}

// fetchTeams is an internal helper to fetch teams with optional name filtering
func (c *Client) fetchTeams(ctx context.Context, name string, requestLimit, offset int) (TeamsResponse, error) {
	reqURL := paginatedURLWithQuery(c.BaseURL+"/teams", requestLimit, offset, buildNameQuery(name))
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return TeamsResponse{}, fmt.Errorf("error getting teams: %w", err)
	}

	var response TeamsResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return TeamsResponse{}, err
	}

	return response, nil
}

// GetTeam retrieves a specific team by ID
func (c *Client) GetTeam(ctx context.Context, teamID string) (*TeamResponse, error) {
	reqURL := resourceURL(c.BaseURL, "teams", teamID)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("error getting team: %w", err)
	}

	var response TeamResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return nil, err
	}

	return &response, nil
}

// CreateTeam creates a new team in DCI
func (c *Client) CreateTeam(ctx context.Context, name string) (*TeamResponse, error) {
	reqBody := CreateTeamRequest{
		Name: name,
	}

	jsonBody, err := json.Marshal(reqBody)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := fmt.Sprintf("%s/teams", c.BaseURL)
	httpResponse, err := c.doJSON(ctx, http.MethodPost, reqURL, jsonBody)
	if err != nil {
		return nil, fmt.Errorf("error creating team: %w", err)
	}

	var response TeamResponse
	if err := decodeResponse(httpResponse, &response, http.StatusCreated); err != nil {
		return nil, err
	}

	return &response, nil
}

// UpdateTeam updates an existing team in DCI
func (c *Client) UpdateTeam(ctx context.Context, teamID string, updates UpdateTeamRequest, opts ...RequestOption) (*TeamResponse, error) {
	jsonBody, err := json.Marshal(updates)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := resourceURL(c.BaseURL, "teams", teamID)
	httpResponse, err := c.doJSON(ctx, http.MethodPut, reqURL, jsonBody, opts...)
	if err != nil {
		return nil, fmt.Errorf("error updating team: %w", err)
	}

	var response TeamResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return nil, err
	}

	return &response, nil
}

// DeleteTeam deletes a team from DCI
func (c *Client) DeleteTeam(ctx context.Context, teamID string, opts ...RequestOption) error {
	reqURL := resourceURL(c.BaseURL, "teams", teamID)
	httpResponse, err := c.doRequest(ctx, http.MethodDelete, reqURL, nil, requestHeaders(opts))
	if err != nil {
		return fmt.Errorf("error deleting team: %w", err)
	}

	return decodeResponse(httpResponse, nil, http.StatusNoContent, http.StatusOK)
}

// GetUsers retrieves all users from DCI
func (c *Client) GetUsers(ctx context.Context, limits ...int) ([]UsersResponse, error) {
	return c.GetUsersFiltered(ctx, "", limits...)
}

// GetUsersFiltered retrieves users with optional name filter
func (c *Client) GetUsersFiltered(ctx context.Context, name string, limits ...int) ([]UsersResponse, error) {
	return paginate(ctx, func(pageLimit, offset int) (UsersResponse, int, error) {
		resp, err := c.fetchUsers(ctx, name, pageLimit, offset)
		resp.Users = limitPage(resp.Users, pageLimit)
		return resp, len(resp.Users), err
	}, limits...)
}

// fetchUsers is an internal helper to fetch users with optional name filtering
func (c *Client) fetchUsers(ctx context.Context, name string, requestLimit, offset int) (UsersResponse, error) {
	reqURL := paginatedURLWithQuery(c.BaseURL+"/users", requestLimit, offset, buildNameQuery(name))
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return UsersResponse{}, fmt.Errorf("error getting users: %w", err)
	}

	var response UsersResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return UsersResponse{}, err
	}

	return response, nil
}

// GetUser retrieves a specific user by ID
func (c *Client) GetUser(ctx context.Context, userID string) (*UserResponse, error) {
	reqURL := resourceURL(c.BaseURL, "users", userID)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("error getting user: %w", err)
	}

	var response UserResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return nil, err
	}

	return &response, nil
}

// CreateUser creates a new user in DCI
func (c *Client) CreateUser(ctx context.Context, name, email, fullname, teamID, password string) (*UserResponse, error) {
	reqBody := CreateUserRequest{
		Name:     name,
		Email:    email,
		Fullname: fullname,
		TeamID:   teamID,
		Password: password,
	}

	jsonBody, err := json.Marshal(reqBody) // #nosec G117 -- password is required in the create-user API request body.
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := fmt.Sprintf("%s/users", c.BaseURL)
	httpResponse, err := c.doJSON(ctx, http.MethodPost, reqURL, jsonBody)
	if err != nil {
		return nil, fmt.Errorf("error creating user: %w", err)
	}

	var response UserResponse
	if err := decodeResponse(httpResponse, &response, http.StatusCreated); err != nil {
		return nil, err
	}

	return &response, nil
}

// UpdateUser updates an existing user in DCI
func (c *Client) UpdateUser(ctx context.Context, userID string, updates UpdateUserRequest, opts ...RequestOption) (*UserResponse, error) {
	jsonBody, err := json.Marshal(updates)
	if err != nil {
		return nil, fmt.Errorf("error marshaling request body: %w", err)
	}

	reqURL := resourceURL(c.BaseURL, "users", userID)
	httpResponse, err := c.doJSON(ctx, http.MethodPut, reqURL, jsonBody, opts...)
	if err != nil {
		return nil, fmt.Errorf("error updating user: %w", err)
	}

	var response UserResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return nil, err
	}

	return &response, nil
}

// DeleteUser deletes a user from DCI
func (c *Client) DeleteUser(ctx context.Context, userID string, opts ...RequestOption) error {
	reqURL := resourceURL(c.BaseURL, "users", userID)
	httpResponse, err := c.doRequest(ctx, http.MethodDelete, reqURL, nil, requestHeaders(opts))
	if err != nil {
		return fmt.Errorf("error deleting user: %w", err)
	}

	return decodeResponse(httpResponse, nil, http.StatusNoContent, http.StatusOK)
}

// GetProducts retrieves all products from DCI
func (c *Client) GetProducts(ctx context.Context, limits ...int) ([]ProductsResponse, error) {
	return c.GetProductsByName(ctx, "", limits...)
}

// GetProductsByName retrieves products filtered by name (empty string for all)
func (c *Client) GetProductsByName(ctx context.Context, name string, limits ...int) ([]ProductsResponse, error) {
	return paginate(ctx, func(pageLimit, offset int) (ProductsResponse, int, error) {
		resp, err := c.fetchProducts(ctx, name, pageLimit, offset)
		resp.Products = limitPage(resp.Products, pageLimit)
		return resp, len(resp.Products), err
	}, limits...)
}

func (c *Client) fetchProducts(ctx context.Context, name string, requestLimit, offset int) (ProductsResponse, error) {
	reqURL := paginatedURLWithQuery(c.BaseURL+"/products", requestLimit, offset, buildNameQuery(name))
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return ProductsResponse{}, fmt.Errorf("error getting products: %w", err)
	}

	var response ProductsResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return ProductsResponse{}, err
	}

	return response, nil
}

// GetProduct retrieves a specific product by ID
func (c *Client) GetProduct(ctx context.Context, productID string) (*ProductResponse, error) {
	reqURL := resourceURL(c.BaseURL, "products", productID)
	httpResponse, err := c.doRequest(ctx, http.MethodGet, reqURL, nil, nil)
	if err != nil {
		return nil, fmt.Errorf("error getting product: %w", err)
	}

	var response ProductResponse
	if err := decodeResponse(httpResponse, &response, http.StatusOK); err != nil {
		return nil, err
	}

	return &response, nil
}
