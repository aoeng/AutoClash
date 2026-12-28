// Package catalog validates the AI-curated, read-only seed catalog.
package catalog

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"strings"
	"time"
)

const maximumCatalogBytes = 1 << 20

var (
	ErrInvalidSchema      = errors.New("unsupported source catalog schema")
	ErrInvalidOptInPolicy = errors.New("public sources must require explicit user opt-in")
	ErrInvalidSource      = errors.New("source catalog entry is invalid")
	ErrDuplicateSourceID  = errors.New("source catalog contains a duplicate ID")
	ErrDuplicateSourceURL = errors.New("source catalog contains a duplicate subscription URL")
)

type Catalog struct {
	SchemaVersion     int       `json:"schemaVersion"`
	CataloguedAt      time.Time `json:"cataloguedAt"`
	Discovery         Discovery `json:"discovery"`
	DefaultEnabled    bool      `json:"defaultEnabled"`
	RequiresUserOptIn bool      `json:"requiresUserOptIn"`
	Sources           []Source  `json:"sources"`
}

type Discovery struct {
	Method                        string `json:"method"`
	GitHubSearchIncludedInProduct bool   `json:"githubSearchIncludedInProduct"`
	ActivityWindowDays            int    `json:"activityWindowDays"`
	Notes                         string `json:"notes"`
}

type Source struct {
	ID                  string    `json:"id"`
	Name                string    `json:"name"`
	PublisherRepository string    `json:"publisherRepository"`
	SubscriptionURL     string    `json:"subscriptionUrl"`
	FormatHint          string    `json:"formatHint"`
	LastPushedAt        time.Time `json:"lastPushedAt"`
	URLCheckedAt        time.Time `json:"urlCheckedAt"`
	URLCheck            string    `json:"urlCheck"`
	ReadmeEvidence      string    `json:"readmeEvidence"`
	RepositoryLicense   string    `json:"repositoryLicense"`
	Enabled             bool      `json:"enabled"`
}

func Read(reader io.Reader) (Catalog, error) {
	var catalog Catalog
	data, err := io.ReadAll(io.LimitReader(reader, maximumCatalogBytes+1))
	if err != nil {
		return Catalog{}, fmt.Errorf("read source catalog: %w", err)
	}
	if len(data) > maximumCatalogBytes {
		return Catalog{}, errors.New("source catalog exceeds the maximum size")
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&catalog); err != nil {
		return Catalog{}, fmt.Errorf("decode source catalog: %w", err)
	}
	var extra any
	if err := decoder.Decode(&extra); !errors.Is(err, io.EOF) {
		return Catalog{}, errors.New("source catalog contains trailing JSON data")
	}
	if err := catalog.Validate(); err != nil {
		return Catalog{}, err
	}
	return catalog, nil
}

func (catalog Catalog) Validate() error {
	if catalog.SchemaVersion != 1 || catalog.CataloguedAt.IsZero() || len(catalog.Sources) == 0 ||
		catalog.Discovery.Method != "ai-curated-static-seed" ||
		catalog.Discovery.GitHubSearchIncludedInProduct ||
		catalog.Discovery.ActivityWindowDays <= 0 ||
		catalog.Discovery.Notes == "" {
		return ErrInvalidSchema
	}
	if catalog.DefaultEnabled || !catalog.RequiresUserOptIn {
		return ErrInvalidOptInPolicy
	}

	seenIDs := make(map[string]struct{}, len(catalog.Sources))
	seenURLs := make(map[string]struct{}, len(catalog.Sources))
	for _, source := range catalog.Sources {
		if err := source.validate(catalog.CataloguedAt); err != nil {
			return fmt.Errorf("%w: %q: %v", ErrInvalidSource, source.ID, err)
		}
		if _, exists := seenIDs[source.ID]; exists {
			return fmt.Errorf("%w: %s", ErrDuplicateSourceID, source.ID)
		}
		if _, exists := seenURLs[source.SubscriptionURL]; exists {
			return fmt.Errorf("%w: %s", ErrDuplicateSourceURL, source.ID)
		}
		seenIDs[source.ID] = struct{}{}
		seenURLs[source.SubscriptionURL] = struct{}{}
	}
	return nil
}

func (source Source) validate(cataloguedAt time.Time) error {
	if strings.TrimSpace(source.ID) == "" || strings.TrimSpace(source.Name) == "" ||
		!validHTTPSGitHubRepository(source.PublisherRepository) ||
		!source.validEndpoint() ||
		source.FormatHint == "" || source.LastPushedAt.IsZero() ||
		source.URLCheckedAt.IsZero() || source.ReadmeEvidence == "" ||
		source.URLCheck != "HEAD returned HTTP 200" || source.Enabled {
		return ErrInvalidSource
	}
	if source.LastPushedAt.After(cataloguedAt) || source.URLCheckedAt.After(cataloguedAt) {
		return ErrInvalidSource
	}
	return nil
}

func validHTTPSGitHubRepository(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "github.com" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	return len(parts) == 2 && parts[0] != "" && parts[1] != ""
}

// The Pages release has no equivalent in the repository's raw branch.
// Bind the exception to one reviewed publisher, ID and exact URL.
func (source Source) validEndpoint() bool {
	if source.ID == "735754647-free-nodes-mihomo" {
		return source.PublisherRepository == "https://github.com/735754647/Free-Nodes" &&
			source.SubscriptionURL == "https://735754647.github.io/Free-Nodes/clash.yaml"
	}
	return validRawGitHubURL(source.SubscriptionURL)
}

func validRawGitHubURL(value string) bool {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme != "https" || parsed.Host != "raw.githubusercontent.com" ||
		parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return false
	}
	parts := strings.Split(strings.Trim(parsed.Path, "/"), "/")
	return len(parts) >= 4 && parts[0] != "" && parts[1] != "" && parts[2] != ""
}

func Decode(data []byte) (Catalog, error) {
	if len(data) > maximumCatalogBytes {
		return Catalog{}, errors.New("source catalog exceeds the maximum size")
	}
	return Read(bytes.NewReader(data))
}
