package tf

import "testing"

func TestParseValidateErrors(t *testing.T) {
	js := `{
	  "valid": false,
	  "error_count": 2,
	  "diagnostics": [
	    {"severity":"error","summary":"Missing required argument","detail":"administrator_login_password is required",
	     "range":{"filename":"main.tf","start":{"line":42}}},
	    {"severity":"warning","summary":"Deprecated","detail":"ignore me"},
	    {"severity":"error","summary":"Invalid value","detail":"expected one of Allow, Deny"}
	  ]
	}`
	diags, ok := ParseValidateErrors([]byte(js))
	if !ok {
		t.Fatal("well-formed JSON should parse")
	}
	if len(diags) != 2 { // warning dropped
		t.Fatalf("got %d diags, want 2 (errors only): %+v", len(diags), diags)
	}
	if diags[0].Summary != "Missing required argument" || diags[0].File != "main.tf" || diags[0].Line != 42 {
		t.Errorf("first diag wrong: %+v", diags[0])
	}
	if diags[1].File != "" || diags[1].Line != 0 {
		t.Errorf("rangeless diag should have empty location: %+v", diags[1])
	}
	// Unparseable input must report ok=false, never a false "clean".
	if _, ok := ParseValidateErrors([]byte("not json")); ok {
		t.Error("garbage input should return ok=false")
	}
}
