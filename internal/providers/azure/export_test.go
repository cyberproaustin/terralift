package azure

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cyberproaustin/terralift/internal/model"
)

func TestExcludedReason(t *testing.T) {
	// Security-critical: secret material + storage data content must be excluded.
	for _, tp := range []string{
		"azurerm_key_vault_secret", "azurerm_key_vault_key", "azurerm_key_vault_certificate",
		"azurerm_storage_blob", "azurerm_storage_container", "azurerm_storage_queue",
		"azurerm_storage_table", "azurerm_storage_share",
		"azurerm_automation_module", "azurerm_log_analytics_workspace_table_custom_log",
	} {
		if excludedReason(tp, "") == "" {
			t.Errorf("%s should be excluded (data-plane/built-in)", tp)
		}
	}
	// Control-plane resources must NOT be excluded.
	for _, tp := range []string{
		"azurerm_storage_account", "azurerm_key_vault", "azurerm_resource_group",
		"azurerm_virtual_network", "azurerm_linux_web_app",
	} {
		if excludedReason(tp, "") != "" {
			t.Errorf("%s should NOT be excluded", tp)
		}
	}
	// $Default consumer group excluded by name; a user consumer group kept.
	dflt := "/subscriptions/s/resourceGroups/r/providers/Microsoft.EventHub/namespaces/n/eventhubs/h/consumergroups/$Default"
	if excludedReason("azurerm_eventhub_consumer_group", dflt) == "" {
		t.Error("$Default consumer group should be excluded")
	}
	user := "/subscriptions/s/resourceGroups/r/providers/Microsoft.EventHub/namespaces/n/eventhubs/h/consumergroups/my-cg"
	if excludedReason("azurerm_eventhub_consumer_group", user) != "" {
		t.Error("user consumer group should NOT be excluded")
	}
}

// containerQualify prefixes generic singleton leaves (default/current) with the RG so
// two container exports don't collide on `<type>.default` when merged; distinctive
// names stay as-is.
func TestContainerQualify(t *testing.T) {
	if got := containerQualify("default", "LabResource"); got != "labresource_default" {
		t.Errorf("generic leaf: got %q, want labresource_default", got)
	}
	if got := containerQualify("current", "IRNowResources"); got != "irnowresources_current" {
		t.Errorf("generic leaf: got %q, want irnowresources_current", got)
	}
	if got := containerQualify("sftpstg123", "LabResource"); got != "sftpstg123" {
		t.Errorf("distinctive name should be untouched, got %q", got)
	}
}

func TestBornName(t *testing.T) {
	cases := map[string]string{
		"/subscriptions/s/resourceGroups/rg-bva-mgmt-eus2-dev":                                 "rg_bva_mgmt_eus2_dev",
		"/subscriptions/s/resourceGroups/rg/providers/Microsoft.Storage/storageAccounts/acct1": "acct1",
		"/subscriptions/s/resourceGroups/rg/.../containers/tfstate":                            "tfstate",
		"9lives": "r_9lives", // leading digit -> prefixed
	}
	for in, want := range cases {
		if got := bornName(in); got != want {
			t.Errorf("bornName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSortedContainers(t *testing.T) {
	inv := &model.Inventory{Resources: map[string]*model.Resource{
		"a": {Container: "rg-b"},
		"b": {Container: "rg-a"},
		"c": {Container: "rg-b"}, // dup
		"d": {Container: ""},     // ignored
	}}
	got := sortedContainers(inv)
	if len(got) != 2 || got[0] != "rg-a" || got[1] != "rg-b" {
		t.Errorf("sortedContainers = %v, want [rg-a rg-b]", got)
	}
}

func TestWriteImportBlocksFromState(t *testing.T) {
	dir := t.TempDir()
	// A resource "id" with a template marker (must be escaped); a data resource (must
	// be skipped — never leak data-plane values); a managed resource whose HCL wasn't
	// authored (must be filtered by `generated`); an empty-id instance (skip); and an
	// index_key resource (must render the indexed address).
	state := `{
	  "resources": [
	    {"mode":"managed","type":"azurerm_virtual_network","name":"vnet",
	     "instances":[{"attributes":{"id":"/subs/vnet-${x}","primary_access_key":"SECRET"}}]},
	    {"mode":"data","type":"azurerm_client_config","name":"cur",
	     "instances":[{"attributes":{"id":"data-plane-should-not-appear"}}]},
	    {"mode":"managed","type":"azurerm_orphan","name":"gone",
	     "instances":[{"attributes":{"id":"/subs/orphan"}}]},
	    {"mode":"managed","type":"azurerm_noid","name":"noid",
	     "instances":[{"attributes":{}}]},
	    {"mode":"managed","type":"azurerm_subnet","name":"snet",
	     "instances":[{"index_key":"app","attributes":{"id":"/subs/snet-app"}}]}
	  ]
	}`
	if err := os.WriteFile(filepath.Join(dir, "terraform.tfstate"), []byte(state), 0o644); err != nil {
		t.Fatal(err)
	}
	generated := map[string]bool{
		"azurerm_virtual_network.vnet": true,
		"azurerm_noid.noid":            true,
		"azurerm_subnet.snet":          true,
		// azurerm_orphan.gone intentionally absent -> must be filtered
	}
	n, err := writeImportBlocksFromState(dir, generated)
	if err != nil {
		t.Fatal(err)
	}
	if n != 2 { // vnet + snet (data skipped, orphan filtered, noid empty-id skipped)
		t.Fatalf("count = %d, want 2", n)
	}
	out, err := os.ReadFile(filepath.Join(dir, "import.tf"))
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.Contains(s, "to = azurerm_virtual_network.vnet") {
		t.Errorf("vnet import block missing:\n%s", s)
	}
	if !strings.Contains(s, `to = azurerm_subnet.snet["app"]`) {
		t.Errorf("indexed address not rendered:\n%s", s)
	}
	if !strings.Contains(s, `$${x}`) { // template marker escaped
		t.Errorf("template marker not escaped:\n%s", s)
	}
	if strings.Contains(s, "SECRET") || strings.Contains(s, "primary_access_key") {
		t.Errorf("non-id attribute leaked into import.tf:\n%s", s)
	}
	if strings.Contains(s, "data-plane-should-not-appear") {
		t.Errorf("data resource id leaked:\n%s", s)
	}
	if strings.Contains(s, "azurerm_orphan") {
		t.Errorf("address absent from generated HCL was not filtered:\n%s", s)
	}
}

func TestWriteImportBlocksFromStateNoState(t *testing.T) {
	// Missing state is benign (hcl-only / empty RG) — no error, no file.
	dir := t.TempDir()
	n, err := writeImportBlocksFromState(dir, nil)
	if err != nil || n != 0 {
		t.Errorf("no-state: n=%d err=%v, want 0/nil", n, err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "import.tf")); statErr == nil {
		t.Error("import.tf written when there was no state")
	}
}

// aztfexport leaks Go's map stringification for on-prem data-gateway references;
// fixAztfexportGoMaps must convert it to a jsonencode object and leave normal HCL alone.
func TestFixAztfexportGoMaps(t *testing.T) {
	dir := t.TempDir()
	main := `resource "azurerm_api_connection" "c" {
  parameter_values = {
    gateway = "map[id:/subscriptions/s/resourceGroups/rg/providers/Microsoft.Web/connectionGateways/gw name:gw type:Microsoft.Web/connectionGateways]"
  }
  name = "keep-me"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := fixAztfexportGoMaps(dir); n != 1 {
		t.Fatalf("fixed = %d, want 1", n)
	}
	out, _ := os.ReadFile(filepath.Join(dir, "main.tf"))
	s := string(out)
	if strings.Contains(s, `"map[`) {
		t.Errorf("map[...] stringification not removed:\n%s", s)
	}
	for _, want := range []string{
		`jsonencode({`,
		`id = "/subscriptions/s/resourceGroups/rg/providers/Microsoft.Web/connectionGateways/gw"`,
		`name = "gw"`,
		`type = "Microsoft.Web/connectionGateways"`,
	} {
		if !strings.Contains(s, want) {
			t.Errorf("missing %q in:\n%s", want, s)
		}
	}
	if !strings.Contains(s, `name = "keep-me"`) {
		t.Errorf("normal attribute was disturbed:\n%s", s)
	}
}

// ensureMssqlAdminPlaceholder injects a blank password only when login is present and
// password absent, records it, and leaves a server that already has one alone.
func TestEnsureMssqlAdminPlaceholder(t *testing.T) {
	dir := t.TempDir()
	main := `resource "azurerm_mssql_server" "needs" {
  name                = "s1"
  administrator_login = "sqladmin"
  version             = "12.0"
}
resource "azurerm_mssql_server" "has" {
  name                         = "s2"
  administrator_login          = "sqladmin"
  administrator_login_password = "already"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	reds := ensureMssqlAdminPlaceholder(dir)
	if len(reds) != 1 || reds[0].Action != "placeholder" {
		t.Fatalf("expected 1 placeholder redaction, got %+v", reds)
	}
	out, _ := os.ReadFile(filepath.Join(dir, "main.tf"))
	s := string(out)
	// The needs-server got exactly one password line; the has-server keeps its own.
	if strings.Count(s, "administrator_login_password") != 2 {
		t.Errorf("expected 2 password attributes total, got:\n%s", s)
	}
	if !strings.Contains(s, `administrator_login_password = "" # TerraLift`) {
		t.Errorf("placeholder not injected:\n%s", s)
	}
	if !strings.Contains(s, `administrator_login_password = "already"`) {
		t.Errorf("existing password disturbed:\n%s", s)
	}
	// Idempotent: a second pass injects nothing more.
	if again := ensureMssqlAdminPlaceholder(dir); len(again) != 0 {
		t.Errorf("second pass should inject nothing, got %+v", again)
	}
}

// curateAztfexportSchema drops empty-enum lines and promotes bare-date timestamps.
func TestCurateAztfexportSchema(t *testing.T) {
	dir := t.TempDir()
	main := `resource "azurerm_windows_web_app" "w" {
  site_config {
    ip_restriction_default_action     = ""
    scm_ip_restriction_default_action = "Deny"
  }
}
resource "azurerm_logic_app_trigger_recurrence" "r" {
  start_time = "2024-11-14"
}
`
	if err := os.WriteFile(filepath.Join(dir, "main.tf"), []byte(main), 0o644); err != nil {
		t.Fatal(err)
	}
	if n := curateAztfexportSchema(dir); n != 2 {
		t.Fatalf("fixed = %d, want 2", n)
	}
	s, _ := os.ReadFile(filepath.Join(dir, "main.tf"))
	out := string(s)
	if strings.Contains(out, `ip_restriction_default_action     = ""`) {
		t.Errorf("empty-enum line should be dropped:\n%s", out)
	}
	if !strings.Contains(out, `scm_ip_restriction_default_action = "Deny"`) {
		t.Errorf("non-empty enum must be preserved:\n%s", out)
	}
	if !strings.Contains(out, `start_time = "2024-11-14T00:00:00Z"`) {
		t.Errorf("bare date not promoted to RFC3339:\n%s", out)
	}
}

// parseGoMap refuses tokens that aren't key:value so a lossy value doesn't produce
// a malformed object.
func TestParseGoMap(t *testing.T) {
	if pairs, ok := parseGoMap("id:a name:b type:c"); !ok || len(pairs) != 3 || pairs[0] != [2]string{"id", "a"} {
		t.Fatalf("clean parse failed: %v ok=%v", pairs, ok)
	}
	if _, ok := parseGoMap("not a map at all"); ok {
		t.Error("non-key:value content should not parse")
	}
	if _, ok := parseGoMap(""); ok {
		t.Error("empty should not parse")
	}
}

// aztfexportEnv must ALWAYS strip TF_PLUGIN_CACHE_DIR: a shared plugin cache raced by
// aztfexport's concurrent per-worker `terraform init`s corrupts the provider binary on
// Windows. No aztfexport invocation may inherit it.
func TestAztfexportEnvStripsPluginCache(t *testing.T) {
	t.Setenv("TF_PLUGIN_CACHE_DIR", filepath.Join("some", "cache"))
	for _, kv := range aztfexportEnv() {
		if strings.HasPrefix(kv, "TF_PLUGIN_CACHE_DIR=") {
			t.Fatalf("aztfexportEnv must strip TF_PLUGIN_CACHE_DIR, got %q", kv)
		}
	}
}
