package catalog

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInitialCatalogIncludesOnlyOptInSourcesFromActivePublicProjects(t *testing.T) {
	t.Parallel()

	path := filepath.Join("..", "..", "..", "..", "data", "sources", "catalog.json")
	contents, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := Decode(contents)
	if err != nil {
		t.Fatal(err)
	}
	if len(catalog.Sources) != 3 {
		t.Fatalf("source count = %d, want 3", len(catalog.Sources))
	}

	publishers := make(map[string]struct{}, len(catalog.Sources))
	for _, source := range catalog.Sources {
		publishers[source.PublisherRepository] = struct{}{}
		if source.Enabled {
			t.Fatalf("source %q is unexpectedly enabled", source.ID)
		}
	}
	if len(publishers) != len(catalog.Sources) {
		t.Fatal("curated sources should have distinct publishers")
	}
}

func TestPagesEndpointRequiresExactReviewedSource(t *testing.T) {
	c := validCatalog()
	src := c.Sources[0]
	src.ID = "735754647-free-nodes-mihomo"
	src.PublisherRepository = "https://github.com/735754647/Free-Nodes"
	src.SubscriptionURL = "https://735754647.github.io/Free-Nodes/clash.yaml"
	c.Sources[0] = src
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*Source){
		func(s *Source) { s.ID = "other" },
		func(s *Source) { s.PublisherRepository = "https://github.com/other/repo" },
		func(s *Source) { s.SubscriptionURL += "?q=1" },
		func(s *Source) { s.SubscriptionURL += ".bak" },
		func(s *Source) { s.SubscriptionURL = "https://other.github.io/Free-Nodes/clash.yaml" },
	} {
		c.Sources[0] = src
		mutate(&c.Sources[0])
		if !errors.Is(c.Validate(), ErrInvalidSource) {
			t.Fatal("accepted an unreviewed Pages source")
		}
	}
}

func TestDecodeRejectsSourcesEnabledByDefault(t *testing.T) {
	t.Parallel()

	catalog := validCatalog()
	catalog.DefaultEnabled = true
	if err := catalog.Validate(); !errors.Is(err, ErrInvalidOptInPolicy) {
		t.Fatalf("error = %v, want opt-in policy error", err)
	}
	catalog = validCatalog()
	catalog.RequiresUserOptIn = false
	if err := catalog.Validate(); !errors.Is(err, ErrInvalidOptInPolicy) {
		t.Fatalf("error = %v, want opt-in policy error", err)
	}
}

func TestValidateRejectsDuplicateSourcesAndInvalidURLs(t *testing.T) {
	t.Parallel()

	t.Run("duplicate ID", func(t *testing.T) {
		t.Parallel()
		catalog := validCatalog()
		catalog.Sources = append(catalog.Sources, catalog.Sources[0])
		if err := catalog.Validate(); !errors.Is(err, ErrDuplicateSourceID) {
			t.Fatalf("error = %v, want duplicate ID", err)
		}
	})

	t.Run("duplicate URL", func(t *testing.T) {
		t.Parallel()
		catalog := validCatalog()
		duplicate := catalog.Sources[0]
		duplicate.ID = "different-id"
		catalog.Sources = append(catalog.Sources, duplicate)
		if err := catalog.Validate(); !errors.Is(err, ErrDuplicateSourceURL) {
			t.Fatalf("error = %v, want duplicate subscription URL", err)
		}
	})

	t.Run("non-GitHub subscription host", func(t *testing.T) {
		t.Parallel()
		catalog := validCatalog()
		catalog.Sources[0].SubscriptionURL = "https://example.com/nodes"
		if err := catalog.Validate(); !errors.Is(err, ErrInvalidSource) {
			t.Fatalf("error = %v, want invalid source", err)
		}
	})

	t.Run("unverified endpoint", func(t *testing.T) {
		t.Parallel()
		catalog := validCatalog()
		catalog.Sources[0].URLCheck = "not checked"
		if err := catalog.Validate(); !errors.Is(err, ErrInvalidSource) {
			t.Fatalf("error = %v, want invalid source", err)
		}
	})
}

func TestDecodeRejectsUnknownFieldsAndMultipleDocuments(t *testing.T) {
	t.Parallel()

	unknownField := []byte(`{"schemaVersion":1,"notAllowed":true}`)
	if _, err := Decode(unknownField); err == nil || errors.Is(err, io.EOF) {
		t.Fatalf("decode unknown field error = %v", err)
	}

	validJSON := `{"schemaVersion":1}`
	_, err := Read(strings.NewReader(validJSON + "\n" + validJSON))
	if err == nil {
		t.Fatal("expected trailing JSON document to be rejected")
	}
}

func TestReadLimitsInputSize(t *testing.T) {
	t.Parallel()

	_, err := Read(bytes.NewReader(bytes.Repeat([]byte("x"), maximumCatalogBytes+100)))
	if err == nil {
		t.Fatal("expected oversized JSON input to fail")
	}
}

func validCatalog() Catalog {
	now := time.Date(2026, 12, 9, 12, 0, 0, 0, time.FixedZone("UTC+8", 8*60*60))
	return Catalog{
		SchemaVersion: 1,
		CataloguedAt:  now,
		Discovery: Discovery{
			Method:                        "ai-curated-static-seed",
			GitHubSearchIncludedInProduct: false,
			ActivityWindowDays:            180,
			Notes:                         "Static seed list",
		},
		DefaultEnabled:    false,
		RequiresUserOptIn: true,
		Sources: []Source{
			{
				ID:                  "seed",
				Name:                "seed",
				PublisherRepository: "https://github.com/owner/repo",
				SubscriptionURL:     "https://raw.githubusercontent.com/owner/repo/main/sub",
				FormatHint:          "auto-detect",
				LastPushedAt:        now.Add(-time.Hour),
				URLCheckedAt:        now.Add(-time.Minute),
				URLCheck:            "HEAD returned HTTP 200",
				ReadmeEvidence:      "README links the source",
				RepositoryLicense:   "NOASSERTION",
				Enabled:             false,
			},
		},
	}
}
