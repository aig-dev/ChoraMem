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
const AttemptAuthorityProtocol = "memory-processing-attempt.v1"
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
	return q.qualify(ctx, purpose, snapshot, "")
}
func (q *HTTPQualifier) QualifyAttempt(ctx context.Context, purpose contract.Purpose, snapshot contract.Snapshot, origin string) error {
	if !contract.ValidAttemptPurpose(purpose) || !contract.ValidAttemptOrigin(origin) {
		return contract.ErrInvalidSnapshot
	}
	return q.qualify(ctx, purpose, snapshot, origin)
}
func (q *HTTPQualifier) qualify(ctx context.Context, purpose contract.Purpose, snapshot contract.Snapshot, origin string) error {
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
	protocol := AuthorityProtocol
	if origin != "" {
		protocol = AttemptAuthorityProtocol
	}
	body, err := json.Marshal(struct {
		Protocol   string           `json:"protocol"`
		Purpose    contract.Purpose `json:"purpose"`
		Processing json.RawMessage  `json:"processing"`
		Origin     string           `json:"origin,omitempty"`
	}{protocol, purpose, metadata, origin})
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
	allowed, err := decodeAuthorityDecision(payload, protocol)
	if err != nil {
		return err
	}
	if !allowed {
		return contract.ErrDenied
	}
	return nil
}

func decodeAuthorityDecision(payload []byte, protocol string) (bool, error) {
	decoder := json.NewDecoder(bytes.NewReader(payload))
	start, err := decoder.Token()
	if err != nil || start != json.Delim('{') {
		return false, contract.ErrUnavailable
	}
	fields := make(map[string]json.RawMessage, 2)
	for decoder.More() {
		token, err := decoder.Token()
		key, ok := token.(string)
		if err != nil || !ok || (key != "protocol" && key != "allowed") {
			return false, contract.ErrUnavailable
		}
		if _, exists := fields[key]; exists {
			return false, contract.ErrUnavailable
		}
		var value json.RawMessage
		if decoder.Decode(&value) != nil {
			return false, contract.ErrUnavailable
		}
		fields[key] = value
	}
	end, err := decoder.Token()
	if err != nil || end != json.Delim('}') || len(fields) != 2 || decoder.Decode(new(any)) != io.EOF {
		return false, contract.ErrUnavailable
	}
	var gotProtocol string
	var allowed *bool
	if json.Unmarshal(fields["protocol"], &gotProtocol) != nil || gotProtocol != protocol || json.Unmarshal(fields["allowed"], &allowed) != nil || allowed == nil {
		return false, contract.ErrUnavailable
	}
	return *allowed, nil
}
