package registry

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/fakeapate/rhiz0me/mtls"
)

type auditRow struct{ name, action string }

type fakeAudit struct{ rows []auditRow }

func (f *fakeAudit) AuditOperator(_ context.Context, name, action, _ string) error {
	f.rows = append(f.rows, auditRow{name, action})
	return nil
}

type mintEnv struct {
	cfg    Config
	out    string
	audit  *fakeAudit
	opts   mintOptions
	minted string // contents of the generated minted.go
	work   string
	mode   os.FileMode
	runs   int
	fail   bool
	cmds   []*exec.Cmd
}

func newMintEnv(t *testing.T) *mintEnv {
	t.Helper()
	dir := t.TempDir()
	e := &mintEnv{audit: &fakeAudit{}, out: filepath.Join(dir, "out")}
	e.cfg = Config{PubDir: filepath.Join(dir, "pub"), MonitorPub: filepath.Join(dir, "mon", "monitor.pub")}
	for _, d := range []string{e.cfg.PubDir, filepath.Dir(e.cfg.MonitorPub)} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	fpub, _, _ := ed25519.GenerateKey(nil)
	mpub, _, _ := ed25519.GenerateKey(nil)
	if err := mtls.WritePub(filepath.Join(e.cfg.PubDir, "factory.pub"), "factory", fpub); err != nil {
		t.Fatal(err)
	}
	if err := mtls.WritePub(e.cfg.MonitorPub, "monitor", mpub); err != nil {
		t.Fatal(err)
	}
	e.opts = mintOptions{Name: "alice", Arch: "amd64", OutDir: e.out, FactoryAddr: "https://f:1", MonitorAddr: "https://m:2", Src: dir}
	return e
}

func (e *mintEnv) builder(ctx context.Context, src, out, arch, work string) error {
	e.cmds = append(e.cmds, operatorBuildCmd(ctx, src, out, arch, work))
	e.runs++
	e.work = work
	st, err := os.Stat(work)
	if err != nil {
		return err
	}
	e.mode = st.Mode().Perm()
	b, err := os.ReadFile(filepath.Join(work, "minted.go"))
	if err != nil {
		return err
	}
	e.minted = string(b)
	if e.fail {
		_ = os.WriteFile(out, []byte("partial"), 0o755)
		return errors.New("boom")
	}
	return os.WriteFile(out, []byte("fake"), 0o644)
}

func (e *mintEnv) mint(t *testing.T) error {
	t.Helper()
	return mintOperator(context.Background(), e.audit, e.cfg, e.opts, e.builder, &strings.Builder{})
}

func mintedConsts(t *testing.T, src string) map[string]string {
	t.Helper()
	f, err := parser.ParseFile(token.NewFileSet(), "minted.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, d := range f.Decls {
		gd, ok := d.(*ast.GenDecl)
		if !ok {
			continue
		}
		for _, s := range gd.Specs {
			vs := s.(*ast.ValueSpec)
			v, err := strconv.Unquote(vs.Values[0].(*ast.BasicLit).Value)
			if err != nil {
				t.Fatal(err)
			}
			out[vs.Names[0].Name] = v
		}
	}
	if f.Name.Name != "identity" || len(out) != 6 {
		t.Fatalf("package %s consts %v", f.Name.Name, out)
	}
	return out
}

func TestMintHappyPath(t *testing.T) {
	e := newMintEnv(t)
	if err := e.mint(t); err != nil {
		t.Fatal(err)
	}
	if e.mode != 0o700 {
		t.Errorf("work mode = %v", e.mode)
	}
	if _, err := os.Stat(e.work); !os.IsNotExist(err) {
		t.Errorf("work dir survives: %v", err)
	}
	c := mintedConsts(t, e.minted)
	priv, _ := base64.StdEncoding.DecodeString(c["mintedKey"])
	pub := ed25519.PrivateKey(priv).Public().(ed25519.PublicKey)
	pins, _ := mtls.ReadPins(operatorsPath(e.cfg))
	if len(pins) != 1 || !pins["alice"].Equal(pub) {
		t.Fatalf("pins %v", pins)
	}
	fp, _ := mtls.ReadPins(filepath.Join(e.cfg.PubDir, "factory.pub"))
	mp, _ := mtls.ReadPins(e.cfg.MonitorPub)
	if c["mintedFactoryPub"] != base64.StdEncoding.EncodeToString(fp["factory"]) ||
		c["mintedMonitorPub"] != base64.StdEncoding.EncodeToString(mp["monitor"]) ||
		c["mintedName"] != "alice" || c["mintedFactoryAddr"] != "https://f:1" || c["mintedMonitorAddr"] != "https://m:2" {
		t.Errorf("consts %v", c)
	}
	if len(e.audit.rows) != 1 || e.audit.rows[0] != (auditRow{"alice", "operator_minted"}) {
		t.Errorf("audit %v", e.audit.rows)
	}
	bin := filepath.Join(e.out, "operatorctl-alice-linux-amd64")
	st, err := os.Stat(bin)
	if err != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("bin %v %v", st, err)
	}
	sum, _ := os.ReadFile(bin + ".sha256")
	if !strings.HasSuffix(string(sum), "  operatorctl-alice-linux-amd64\n") {
		t.Errorf("sha256 file %q", sum)
	}
	st, _ = os.Stat(operatorsPath(e.cfg))
	if st.Mode().Perm() != 0o644 {
		t.Errorf("operators mode %v", st.Mode())
	}
}

func TestMintBuilderFailureCleansUp(t *testing.T) {
	e := newMintEnv(t)
	e.fail = true
	if err := e.mint(t); err == nil {
		t.Fatal("want error")
	}
	if _, err := os.Stat(e.work); !os.IsNotExist(err) {
		t.Error("work dir survives")
	}
	if _, err := os.Stat(operatorsPath(e.cfg)); !os.IsNotExist(err) {
		t.Error("operators written")
	}
	if ents, _ := os.ReadDir(e.out); len(ents) != 0 {
		t.Errorf("leftover %v", ents)
	}
	if len(e.audit.rows) != 0 {
		t.Errorf("audit %v", e.audit.rows)
	}
}

func TestMintRejects(t *testing.T) {
	e := newMintEnv(t)
	if err := e.mint(t); err != nil {
		t.Fatal(err)
	}
	runs := e.runs
	for _, c := range []struct{ name, arch string }{
		{"alice", "amd64"}, {"factory", "amd64"}, {"monitor", "amd64"}, {"Bad_Name", "amd64"}, {"", "amd64"}, {"bob", "riscv"},
	} {
		e.opts.Name, e.opts.Arch = c.name, c.arch
		if err := e.mint(t); err == nil {
			t.Errorf("%+v accepted", c)
		}
	}
	if e.runs != runs {
		t.Error("builder ran for a rejected mint")
	}
}

func TestMintNeedsStack(t *testing.T) {
	e := newMintEnv(t)
	os.Remove(e.cfg.MonitorPub)
	err := e.mint(t)
	if err == nil || !strings.Contains(err.Error(), "start the stack first") {
		t.Fatalf("err %v", err)
	}
}

func TestRevoke(t *testing.T) {
	e := newMintEnv(t)
	if err := e.mint(t); err != nil {
		t.Fatal(err)
	}
	e.opts.Name = "bob"
	if err := e.mint(t); err != nil {
		t.Fatal(err)
	}
	if err := revokeOperator(context.Background(), e.audit, e.cfg, "alice"); err != nil {
		t.Fatal(err)
	}
	pins, _ := mtls.ReadPins(operatorsPath(e.cfg))
	if _, ok := pins["alice"]; ok || len(pins) != 1 {
		t.Errorf("pins %v", pins)
	}
	if last := e.audit.rows[len(e.audit.rows)-1]; last != (auditRow{"alice", "operator_revoked"}) {
		t.Errorf("audit %v", e.audit.rows)
	}
	if err := revokeOperator(context.Background(), e.audit, e.cfg, "nobody"); err == nil {
		t.Error("unknown name accepted")
	}
}

func TestOperatorBuildCmdCarriesNoKey(t *testing.T) {
	e := newMintEnv(t)
	if err := e.mint(t); err != nil {
		t.Fatal(err)
	}
	key := mintedConsts(t, e.minted)["mintedKey"]
	if len(e.cmds) != 1 || len(key) < 16 {
		t.Fatalf("cmds %d key len %d", len(e.cmds), len(key))
	}
	all := strings.Join(append(e.cmds[0].Args, e.cmds[0].Env...), "\x00")
	for i := 0; i+16 <= len(key); i++ {
		if strings.Contains(all, key[i:i+16]) {
			t.Fatalf("key substring at %d in build command", i)
		}
	}
	if !strings.Contains(all, "GOARCH=amd64") || !strings.Contains(all, "GOCACHE="+filepath.Join(e.work, "cache")) {
		t.Errorf("env %v", e.cmds[0].Env)
	}
}

func TestMintRejectsPlainHTTP(t *testing.T) {
	e := newMintEnv(t)
	e.opts.MonitorAddr = "http://m:2"
	if err := e.mint(t); err == nil || e.runs != 0 {
		t.Fatalf("err %v runs %d", err, e.runs)
	}
}

func TestRewriteOperatorsConcurrentEditsAllLand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "operators")
	const n = 20
	var wg sync.WaitGroup
	for i := range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			line := fmt.Sprintf("op%d key", i)
			if err := rewriteOperators(path, func(l []string) ([]string, bool) { return append(l, line), true }); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(strings.Fields(string(b))) / 2; got != n {
		t.Fatalf("%d of %d concurrent edits landed", got, n)
	}
}
