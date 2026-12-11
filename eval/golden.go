package eval

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
)

// Golden is one dataset record: an input plus whatever is known about the
// desired behaviour. Datasets are stored as human-readable JSONL.
type Golden struct {
	ID            string         `json:"id"`
	Name          string         `json:"name,omitempty"`
	Input         string         `json:"input"`
	Expected      string         `json:"expected,omitempty"`
	ExpectedTools []string       `json:"expected_tools,omitempty"`
	Context       []string       `json:"context,omitempty"` // retrieval ground truth for judge metrics
	Tags          []string       `json:"tags,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
}

// DisplayName returns Name, falling back to ID.
func (g Golden) DisplayName() string {
	if g.Name != "" {
		return g.Name
	}
	return g.ID
}

// LoadGoldens reads a JSONL dataset (one JSON object per record). Unknown
// fields are rejected so typos in dataset files fail loudly.
func LoadGoldens(r io.Reader) ([]Golden, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var out []Golden
	for n := 1; ; n++ {
		var g Golden
		err := dec.Decode(&g)
		if err == io.EOF {
			return out, nil
		}
		if err != nil {
			return nil, fmt.Errorf("eval: golden record %d: %w", n, err)
		}
		out = append(out, g)
	}
}

// LoadGoldensFile is LoadGoldens for a file path.
func LoadGoldensFile(path string) ([]Golden, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return LoadGoldens(f)
}
