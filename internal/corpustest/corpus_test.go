package corpustest

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCorpus_Count(t *testing.T) {
	assert.Len(t, Corpus, 24)
}

func TestCorpus_UniqueNames(t *testing.T) {
	names := make(map[string]bool)
	for _, spec := range Corpus {
		assert.False(t, names[spec.Name], "Duplicate name found: %s", spec.Name)
		names[spec.Name] = true
	}
}

func TestCorpus_UniqueFilenames(t *testing.T) {
	filenames := make(map[string]bool)
	for _, spec := range Corpus {
		assert.False(t, filenames[spec.Filename], "Duplicate filename found: %s", spec.Filename)
		filenames[spec.Filename] = true
	}
}

func TestCorpus_ValidURLs(t *testing.T) {
	for _, s := range manifest {
		t.Run(s.Name, func(t *testing.T) {
			assert.True(t, strings.HasPrefix(s.downloadURL(rawGitHubBase), "https://"),
				"%s URL should start with https://", s.Name)
		})
	}
}

func TestCorpus_ValidFormats(t *testing.T) {
	for _, spec := range Corpus {
		t.Run(spec.Name, func(t *testing.T) {
			assert.Contains(t, []string{"json", "yaml"}, spec.Format,
				"%s format should be json or yaml", spec.Name)

			// Verify filename matches format
			ext := filepath.Ext(spec.Filename)
			if spec.Format == "json" {
				assert.Equal(t, ".json", ext)
			} else {
				assert.Contains(t, []string{".yaml", ".yml"}, ext)
			}
		})
	}
}

func TestCorpus_ValidOASVersions(t *testing.T) {
	for _, spec := range Corpus {
		t.Run(spec.Name, func(t *testing.T) {
			assert.Regexp(t, oasVersionPattern, spec.OASVersion,
				"%s should have a valid OAS version", spec.Name)
		})
	}
}

func TestCorpus_OrderedBySize(t *testing.T) {
	for i := 1; i < len(Corpus); i++ {
		assert.LessOrEqual(t, Corpus[i-1].SizeBytes, Corpus[i].SizeBytes,
			"%s should be listed after %s", Corpus[i-1].Name, Corpus[i].Name)
	}
}

func TestCorpus_PinnedURLs(t *testing.T) {
	for i, s := range manifest {
		if !s.pinned() {
			continue
		}
		u := s.downloadURL(rawGitHubBase)
		t.Run(s.Name, func(t *testing.T) {
			assert.Equal(t, s.Name, Corpus[i].Name)
			assert.True(t, strings.HasPrefix(u, rawGitHubBase+"/"),
				"%s should download from raw.githubusercontent.com", s.Name)
			assert.Contains(t, u, "/"+s.Commit+"/")
		})
	}
}

func TestGetSpecs_ExcludesLarge(t *testing.T) {
	specs := GetSpecs(false)
	for _, spec := range specs {
		assert.False(t, spec.IsLarge, "GetSpecs(false) should exclude large specs")
	}
}

func TestGetSpecs_IncludesLarge(t *testing.T) {
	specsWithLarge := GetSpecs(true)
	specsWithoutLarge := GetSpecs(false)
	assert.Greater(t, len(specsWithLarge), len(specsWithoutLarge),
		"GetSpecs(true) should include more specs than GetSpecs(false)")
}

func TestGetValidSpecs(t *testing.T) {
	validSpecs := GetValidSpecs(false)
	for _, spec := range validSpecs {
		assert.True(t, spec.ExpectedValid, "GetValidSpecs should only return valid specs")
		assert.Equal(t, 0, spec.ExpectedErrors, "Valid specs should have 0 expected errors")
	}
}

func TestGetInvalidSpecs(t *testing.T) {
	invalidSpecs := GetInvalidSpecs(false)
	for _, spec := range invalidSpecs {
		assert.False(t, spec.ExpectedValid, "GetInvalidSpecs should only return invalid specs")
		assert.Greater(t, spec.ExpectedErrors, 0, "Invalid specs should have >0 expected errors")
	}
}

func TestGetLargeSpecs(t *testing.T) {
	names := make([]string, 0, 2)
	for _, spec := range GetLargeSpecs() {
		assert.True(t, spec.IsLarge)
		names = append(names, spec.Name)
	}
	assert.ElementsMatch(t, []string{"Stripe", "MicrosoftGraph"}, names)
}

func TestGetByName(t *testing.T) {
	t.Run("found", func(t *testing.T) {
		spec := GetByName("Stripe")
		assert.NotNil(t, spec)
		assert.Equal(t, "Stripe", spec.Name)
	})

	t.Run("not_found", func(t *testing.T) {
		spec := GetByName("NonExistent")
		assert.Nil(t, spec)
	})
}

func TestSpecInfo_GetLocalPath(t *testing.T) {
	cached := GetByName("Stripe")
	require.NotNil(t, cached)
	assert.Equal(t, filepath.Join(CorpusDir(), "stripe-spec3.yaml"), cached.GetLocalPath())

	vendored := GetByName("Petstore")
	require.NotNil(t, vendored)
	assert.Equal(t, filepath.Join(CorpusDir(), "vendored", "petstore-swagger.json"), vendored.GetLocalPath())
}

func TestCorpus_VendoredFiles(t *testing.T) {
	var vendored []string
	for _, spec := range Corpus {
		if spec.Vendored {
			vendored = append(vendored, spec.Name)
		}
	}
	assert.ElementsMatch(t, []string{"Petstore", "PetstoreV30", "PetstoreV31", "FlightQuery", "FlightTags"}, vendored)
}

func TestCorpusDir(t *testing.T) {
	dir := CorpusDir()
	assert.True(t, strings.HasSuffix(dir, filepath.Join("testdata", "corpus")),
		"CorpusDir should end with testdata/corpus")
}

func TestVersionCoverage(t *testing.T) {
	// Verify we have good version coverage
	versions := make(map[string]int)
	for _, spec := range Corpus {
		versions[spec.OASVersion]++
	}

	assert.GreaterOrEqual(t, versions["2.0"], 1, "Should have at least 1 OAS 2.0 spec")
	assert.GreaterOrEqual(t, versions["3.0.0"], 1, "Should have at least 1 OAS 3.0.0 spec")
	assert.GreaterOrEqual(t, versions["3.1.0"], 1, "Should have at least 1 OAS 3.1.0 spec")
	assert.GreaterOrEqual(t, versions["3.2.0"], 1, "Should have at least 1 OAS 3.2.0 spec")
}

func TestFormatCoverage(t *testing.T) {
	// Verify we have both JSON and YAML coverage
	formats := make(map[string]int)
	for _, spec := range Corpus {
		formats[spec.Format]++
	}

	assert.GreaterOrEqual(t, formats["json"], 1, "Should have at least 1 JSON spec")
	assert.GreaterOrEqual(t, formats["yaml"], 1, "Should have at least 1 YAML spec")
}
