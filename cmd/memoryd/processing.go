package main

import (
	"errors"
	controlservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"strings"
	"unicode"
)

func processingQualifierFromConfig(c config) (controlservice.Qualifier, error) {
	if c.processingCheckerToken != "" && (len(c.processingCheckerToken) < 32 || strings.IndexFunc(c.processingCheckerToken, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) >= 0) {
		return nil, errors.New("MEMORYD_PROCESSING_CHECKER_TOKEN must contain at least 32 bytes and no whitespace or control characters")
	}
	if c.processingAuthorityURL == "" && c.processingAuthorityToken == "" {
		return nil, nil
	}
	return controlservice.NewHTTPQualifier(c.processingAuthorityURL, c.processingAuthorityToken, c.processingAuthorityTimeout)
}
