package processing

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"

	contract "github.com/aig-dev/ChoraMem/processing"
	"google.golang.org/protobuf/encoding/protojson"
)

const AuthorityProtocol = "memory-processing-authority.v1"
const DefaultAuthorityTimeout = 5 * time.Second

// HTTPQualifier asks the product's source authority using only permission
// metadata. It has no database capability and never caches a positive result.
// The fixed operator endpoint is not derived from content or caller input.
type HTTPQualifier struct {
	endpoint, token string
	client          *http.Client
}

func NewHTTPQualifier(endpoint, token string, timeout time.Duration) (*HTTPQualifier, error) {
	parsed, err := url.Parse(endpoint)
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.User != nil || parsed.Fragment != "" {
		return nil, errors.New("processing authority requires an absolute HTTP(S) endpoint without user info or fragment")
	}
	if token == "" || strings.IndexFunc(token, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0 {
		return nil, errors.New("processing authority requires a valid bearer token")
	}
	if timeout < 0 {
		return nil, errors.New("processing authority timeout must be positive")
	}
	if timeout == 0 {
		timeout = DefaultAuthorityTimeout
	}
	return &HTTPQualifier{endpoint: endpoint, token: token, client: &http.Client{Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}
func (q *HTTPQualifier) Qualify(ctx context.Context, purpose contract.Purpose, snapshot contract.Snapshot) error {
	if !contract.ValidPurpose(purpose) {
		return contract.ErrInvalidSnapshot
	}
	value, err := contract.ToProto(&snapshot)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	metadata, err := (protojson.MarshalOptions{UseProtoNames: true}).Marshal(value)
	if err != nil {
		return contract.ErrInvalidSnapshot
	}
	body, err := json.Marshal(struct {
		Protocol   string           `json:"protocol"`
		Purpose    contract.Purpose `json:"purpose"`
		Processing json.RawMessage  `json:"processing"`
	}{AuthorityProtocol, purpose, metadata})
	if err != nil {
		return contract.ErrInvalidSnapshot
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, q.endpoint, bytes.NewReader(body))
	if err != nil {
		return contract.ErrUnavailable
	}
	request.Header.Set("Authorization", "Bearer "+q.token)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Cache-Control", "no-store")
	// POST is not transport-retryable; there is no application retry or redirect.
	response, err := q.client.Do(request)
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return contract.ErrUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusForbidden {
		return contract.ErrDenied
	}
	if response.StatusCode != http.StatusOK {
		return contract.ErrUnavailable
	}
	payload, err := io.ReadAll(io.LimitReader(response.Body, 4097))
	if err != nil || len(payload) > 4096 {
		return contract.ErrUnavailable
	}
	var decision struct {
		Protocol string `json:"protocol"`
		Allowed  *bool  `json:"allowed"`
	}
	decoder := json.NewDecoder(bytes.NewReader(payload))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decision); err != nil {
		return contract.ErrUnavailable
	}
	if decoder.Decode(new(any)) != io.EOF || decision.Protocol != AuthorityProtocol || decision.Allowed == nil {
		return contract.ErrUnavailable
	}
	if !*decision.Allowed {
		return contract.ErrDenied
	}
	return nil
}
