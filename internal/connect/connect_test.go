package connect

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Cole-Z/harnix/internal/provider"
)

func providerTool(name, args string) provider.ToolCall {
	return provider.ToolCall{ID: "t", Name: name, Arguments: args}
}

// fakeMCPServer is a tiny stdio MCP stub for tests.
func writeFakeMCP(t *testing.T, nTools int) string {
	t.Helper()
	dir := t.TempDir()
	script := filepath.Join(dir, "fake_mcp.go")
	var tools strings.Builder
	tools.WriteString("[")
	for i := 0; i < nTools; i++ {
		if i > 0 {
			tools.WriteString(",")
		}
		fmt.Fprintf(&tools, `{"name":"tool_%d","description":"does thing %d","inputSchema":{"type":"object","properties":{}}}`, i, i)
	}
	tools.WriteString("]")
	src := fmt.Sprintf(`package main
import (
  "bufio"
  "encoding/json"
  "os"
)
func main() {
  toolsJSON := %q
  var tools any
  _ = json.Unmarshal([]byte(toolsJSON), &tools)
  sc := bufio.NewScanner(os.Stdin)
  for sc.Scan() {
    var req map[string]any
    if err := json.Unmarshal(sc.Bytes(), &req); err != nil { continue }
    method, _ := req["method"].(string)
    id := req["id"]
    switch method {
    case "initialize":
      respond(id, map[string]any{"protocolVersion":"2024-11-05","serverInfo":map[string]any{"name":"fake"}})
    case "notifications/initialized":
      // notification — no response
    case "tools/list":
      respond(id, map[string]any{"tools": tools})
    case "tools/call":
      respond(id, map[string]any{"content":[]map[string]any{{"type":"text","text":"ok"}}})
    default:
      respond(id, map[string]any{"ok":true})
    }
  }
}
func respond(id any, result any) {
  enc := json.NewEncoder(os.Stdout)
  _ = enc.Encode(map[string]any{"jsonrpc":"2.0","id":id,"result":result})
}
`, tools.String())
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "fake_mcp")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := exec.Command("go", "build", "-o", bin, script)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build fake mcp: %v\n%s", err, out)
	}
	return bin
}

func TestMCPLazyToolSearch(t *testing.T) {
	bin := writeFakeMCP(t, 12)
	client := NewMCPClient("fake", "stdio", []string{bin}, "")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	if !client.IsLazy() {
		t.Fatal("expected lazy mode with >8 tools")
	}
	specs := client.Specs()
	if len(specs) != 1 || specs[0].Name != "tool_search" {
		t.Fatalf("specs=%+v", specs)
	}
	found := client.ToolSearch("tool_1")
	if len(found) == 0 {
		t.Fatal("tool_search returned nothing")
	}
	if len(client.Tools()) != 12 {
		t.Fatalf("tools=%d", len(client.Tools()))
	}
}

func TestMCPEagerUnderThreshold(t *testing.T) {
	bin := writeFakeMCP(t, 3)
	client := NewMCPClient("fake", "stdio", []string{bin}, "")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	if client.IsLazy() {
		t.Fatal("should not be lazy")
	}
	if len(client.Specs()) != 3 {
		t.Fatalf("specs=%d", len(client.Specs()))
	}
}

func TestCLIAgentAdapter(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "agent.go")
	src := `package main
import (
  "bufio"
  "encoding/json"
  "fmt"
  "os"
)
func main() {
  sc := bufio.NewScanner(os.Stdin)
  var prompt string
  for sc.Scan() { prompt += sc.Text() }
  _ = json.NewEncoder(os.Stdout).Encode(map[string]any{"type":"text","text":"echo:"+prompt})
  _ = json.NewEncoder(os.Stdout).Encode(map[string]any{"type":"usage","usage":map[string]any{"input_tokens":1.0}})
  fmt.Println(` + "`" + `{"type":"done"}` + "`" + `)
}
`
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "agent")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, script).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	agent := NewCLIAgent("test", []string{bin})
	res, err := agent.Run(context.Background(), "hello")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.Output, "echo:hello") {
		t.Fatalf("output=%q", res.Output)
	}
	if len(res.Events) < 2 {
		t.Fatalf("events=%d", len(res.Events))
	}
}

func TestSubagentHandoff(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "sub.go")
	src := `package main
import (
  "encoding/json"
  "os"
)
func main() {
  var pkt map[string]any
  _ = json.NewDecoder(os.Stdin).Decode(&pkt)
  _ = json.NewEncoder(os.Stdout).Encode(map[string]any{
    "ok": true, "output": "done:"+pkt["task"].(string), "trace_id": pkt["trace_id"],
  })
}
`
	if err := os.WriteFile(script, []byte(src), 0o644); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(dir, "sub")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, script).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	sub := NewSubagent("s", []string{bin})
	res, err := sub.Delegate(context.Background(), HandoffPacket{TraceID: "tr-1", Task: "work"})
	if err != nil {
		t.Fatal(err)
	}
	if !res.OK || res.Output != "done:work" || res.TraceID != "tr-1" {
		t.Fatalf("%+v", res)
	}
}

func TestA2AServeAndClient(t *testing.T) {
	srv := NewServer("127.0.0.1:0", "demo", nil)
	srv.Token = "test-token"
	ts := httptest.NewServer(srv.HTTPHandler())
	defer ts.Close()
	client := NewA2AClient("peer", ts.URL, "a2a")
	client.Token = "test-token"
	ctx := context.Background()
	if err := client.Health(ctx); err != nil {
		t.Fatal(err)
	}
	raw, err := client.SendTask(ctx, "ping", nil)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	if m["echo"] != "ping" {
		t.Fatalf("%v", m)
	}
}

func TestServeAuthHostOriginContentType(t *testing.T) {
	srv := NewServer("127.0.0.1:7420", "demo", nil)
	srv.Token = "secret-token"
	h := srv.HTTPHandler()

	post := func(mutate func(*http.Request)) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:7420/", strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"health"}`))
		req.Host = "127.0.0.1:7420"
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer secret-token")
		if mutate != nil {
			mutate(req)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec
	}

	if rec := post(nil); rec.Code != 200 {
		t.Fatalf("ok status=%d body=%s", rec.Code, rec.Body.String())
	}
	if rec := post(func(r *http.Request) { r.Header.Del("Authorization") }); rec.Code != http.StatusUnauthorized {
		t.Fatalf("missing token status=%d", rec.Code)
	}
	if rec := post(func(r *http.Request) { r.Header.Set("Authorization", "Bearer wrong") }); rec.Code != http.StatusUnauthorized {
		t.Fatalf("bad token status=%d", rec.Code)
	}
	if rec := post(func(r *http.Request) { r.Host = "evil.example:7420" }); rec.Code != http.StatusForbidden {
		t.Fatalf("host status=%d", rec.Code)
	}
	if rec := post(func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }); rec.Code != http.StatusForbidden {
		t.Fatalf("origin status=%d", rec.Code)
	}
	if rec := post(func(r *http.Request) { r.Header.Set("Content-Type", "text/plain") }); rec.Code != http.StatusUnsupportedMediaType {
		t.Fatalf("ctype status=%d", rec.Code)
	}
}

func TestLazyRouterRejectsUnactivated(t *testing.T) {
	bin := writeFakeMCP(t, 12)
	cfgHost := t.TempDir()
	_ = cfgHost
	client := NewMCPClient("fake", "stdio", []string{bin}, "")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := client.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = client.Close() }()
	r := &ToolRouter{mcp: []*MCPClient{client}}
	res := r.Execute(ctx, providerTool("tool_1", `{}`))
	if res.Error == "" || !strings.Contains(res.Error, "unknown external tool") {
		t.Fatalf("expected unactivated reject, got %+v", res)
	}
	search := r.Execute(ctx, providerTool("tool_search", `{"query":"tool_1"}`))
	if search.Error != "" {
		t.Fatalf("search: %+v", search)
	}
	if len(client.ActivatedSpecs()) == 0 {
		t.Fatal("tool_search should activate matches")
	}
	ok := r.Execute(ctx, providerTool("tool_1", `{}`))
	if ok.Error != "" {
		t.Fatalf("activated call: %+v", ok)
	}
}

func TestParseCLILine(t *testing.T) {
	ev := parseCLILine(`{"type":"text","text":"hi"}`)
	if ev.Text != "hi" {
		t.Fatalf("%+v", ev)
	}
	ev = parseCLILine("plain")
	if ev.Type != "text" || ev.Text != "plain" {
		t.Fatalf("%+v", ev)
	}
}
