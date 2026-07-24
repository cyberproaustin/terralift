package tf

import "encoding/json"

// Diag is one `terraform validate` diagnostic reduced to what a report needs.
type Diag struct {
	Summary string `json:"summary"`
	Detail  string `json:"detail"`
	File    string `json:"file"`
	Line    int    `json:"line"`
}

// ParseValidateErrors extracts the ERROR-severity diagnostics from
// `terraform validate -json` output. Warnings are dropped — this is a hard schema
// gate, and warnings (e.g. deprecations) are not blockers. Returns nil on unparseable
// input so a malformed report never masquerades as "clean".
func ParseValidateErrors(jsonOut []byte) ([]Diag, bool) {
	var v struct {
		Valid       bool `json:"valid"`
		Diagnostics []struct {
			Severity string `json:"severity"`
			Summary  string `json:"summary"`
			Detail   string `json:"detail"`
			Range    *struct {
				Filename string `json:"filename"`
				Start    struct {
					Line int `json:"line"`
				} `json:"start"`
			} `json:"range"`
		} `json:"diagnostics"`
	}
	if err := json.Unmarshal(jsonOut, &v); err != nil {
		return nil, false
	}
	var out []Diag
	for _, d := range v.Diagnostics {
		if d.Severity != "error" {
			continue
		}
		dg := Diag{Summary: d.Summary, Detail: d.Detail}
		if d.Range != nil {
			dg.File = d.Range.Filename
			dg.Line = d.Range.Start.Line
		}
		out = append(out, dg)
	}
	return out, true
}
