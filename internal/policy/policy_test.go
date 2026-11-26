package policy

import (
	"errors"
	"strings"
	"sync"
	"testing"

	"go.uber.org/goleak"
)

func TestMain(m *testing.M) {
	goleak.VerifyTestMain(m)
}

func TestDefaultAndNew(t *testing.T) {
	t.Parallel()

	set := Default()
	if !set.CanBroadcast(false) || set.CanBroadcast(true) {
		t.Fatal("default broadcast policy is wrong")
	}
	if set.AIApproval() != ApprovalOnce || set.EditConflict() != "ask" {
		t.Fatalf("defaults = %q %q", set.AIApproval(), set.EditConflict())
	}
	for _, command := range []string{
		"rm -rf /", "rm -rf /var/log", "find /tmp -name '*.log' -delete",
		"mv old /etc/config", "dd if=/dev/zero of=/dev/sda", "mkfs.ext4 /dev/sda1",
		"fdisk /dev/sda", "mount /dev/sdb1 /mnt", "sudo shutdown -h now",
		"apt-get upgrade -y", "chmod -R 777 /srv", "systemctl stop nginx",
		"kill -9 1234", "git reset --hard", "docker system prune -a",
		"iptables -F", "userdel bob", "crontab -r",
	} {
		if got := set.CheckCommand(command); got != DecisionConfirm {
			t.Fatalf("CheckCommand(%q) = %q", command, got)
		}
	}
	if got := set.CheckCommand("echo hello"); got != DecisionAllow {
		t.Fatalf("CheckCommand(safe) = %q", got)
	}

	if _, err := New(Options{AIApproval: "bogus"}); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("New(bad approval) error = %v", err)
	}
	if _, err := New(Options{EditConflict: "bogus"}); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("New(bad conflict) error = %v", err)
	}
	if _, err := New(Options{DangerousRules: []string{"["}}); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("New(bad regex) error = %v", err)
	}
	if _, err := New(Options{DangerousRules: make([]string, MaxRules+1)}); !errors.Is(err, ErrTooManyRules) {
		t.Fatalf("New(too many rules) error = %v", err)
	}

	custom, err := New(Options{
		BroadcastProtected: false,
		AIApproval:         ApprovalDeny,
		TunnelExposure:     true,
		EditConflict:       "overwrite",
		DangerousRules:     []string{`kubectl delete`},
	})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if !custom.CanBroadcast(true) || custom.AIApproval() != ApprovalDeny || custom.EditConflict() != "overwrite" {
		t.Fatalf("custom policy = %+v", custom)
	}
	if got := custom.CheckCommand("kubectl delete pod x"); got != DecisionConfirm {
		t.Fatalf("custom rule decision = %q", got)
	}
}

func TestSetBroadcast(t *testing.T) {
	t.Parallel()

	set := Default()
	set.SetBroadcastProtected(false)
	if !set.CanBroadcast(true) {
		t.Fatal("unprotected broadcast policy still blocks protected hosts")
	}
	set.SetBroadcastProtected(true)
	if set.CanBroadcast(true) {
		t.Fatal("protected host allowed after re-enabling policy")
	}
}

func TestSetCommandRules(t *testing.T) {
	t.Parallel()

	set := Default()
	if err := set.AddDangerousRule("sudo -i"); err != nil {
		t.Fatalf("AddDangerousRule() error = %v", err)
	}
	if got := set.CheckCommand("sudo -i"); got != DecisionConfirm {
		t.Fatalf("custom rule decision = %q", got)
	}
	if err := set.AddDangerousRule("sudo -i"); err != nil {
		t.Fatalf("AddDangerousRule(duplicate) error = %v", err)
	}
	if rules := set.DangerousRules(); len(rules) != len(defaultDangerousRules)+1 {
		t.Fatalf("rules = %v", rules)
	}
	if err := set.AddDangerousRule(""); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("AddDangerousRule(empty) error = %v", err)
	}
	if err := set.AddDangerousRule("["); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("AddDangerousRule(bad regex) error = %v", err)
	}
	if err := set.AddDangerousRule(strings.Repeat("a", maxPatternLen+1)); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("AddDangerousRule(long) error = %v", err)
	}

	rules := set.DangerousRules()
	rules[0] = "mutated"
	if set.DangerousRules()[0] == "mutated" {
		t.Fatal("DangerousRules() exposed the internal slice")
	}
	if got := set.CheckCommand("   "); got != DecisionDeny {
		t.Fatalf("CheckCommand(empty) = %q", got)
	}
}

func TestAIApproval(t *testing.T) {
	t.Parallel()

	tests := []struct {
		mode     Approval
		readOnly bool
		want     Decision
	}{
		{mode: ApprovalOnce, want: DecisionConfirm},
		{mode: ApprovalSession, want: DecisionConfirm},
		{mode: ApprovalAlways, want: DecisionAllow},
		{mode: ApprovalDeny, want: DecisionDeny},
		{mode: ApprovalReadOnly, readOnly: true, want: DecisionAllow},
		{mode: ApprovalReadOnly, readOnly: false, want: DecisionDeny},
	}

	for _, tt := range tests {
		t.Run(string(tt.mode), func(t *testing.T) {
			t.Parallel()

			set := Default()
			if err := set.SetAIApproval(tt.mode); err != nil {
				t.Fatalf("SetAIApproval() error = %v", err)
			}
			if got := set.CanUseAI("shell", tt.readOnly); got != tt.want {
				t.Fatalf("CanUseAI() = %q, want %q", got, tt.want)
			}
		})
	}

	set := Default()
	if err := set.SetAIApproval("bogus"); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("SetAIApproval(bad) error = %v", err)
	}
	if got := set.CanUseAI("  ", false); got != DecisionDeny {
		t.Fatalf("CanUseAI(empty tool) = %q", got)
	}
}

func TestTunnelExposure(t *testing.T) {
	t.Parallel()

	set := Default()
	tests := []struct {
		name      string
		bind      string
		confirmed bool
		want      Decision
	}{
		{name: "loopback", bind: "127.0.0.1:8080", want: DecisionAllow},
		{name: "localhost", bind: "localhost:8080", want: DecisionAllow},
		{name: "invalid", bind: "8080", want: DecisionDeny},
		{name: "external unconfirmed", bind: "0.0.0.0:8080", want: DecisionConfirm},
		{name: "external denied", bind: "0.0.0.0:8080", confirmed: true, want: DecisionDeny},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := set.CheckTunnelExposure(tt.bind, tt.confirmed); got != tt.want {
				t.Fatalf("CheckTunnelExposure() = %q, want %q", got, tt.want)
			}
		})
	}

	set.SetTunnelExposure(true)
	if got := set.CheckTunnelExposure("0.0.0.0:8080", true); got != DecisionAllow {
		t.Fatalf("confirmed external bind = %q", got)
	}
}

func TestEditConflict(t *testing.T) {
	t.Parallel()

	set := Default()
	for _, value := range []string{"ask", "overwrite", "skip"} {
		if err := set.SetEditConflict(value); err != nil {
			t.Fatalf("SetEditConflict(%q) error = %v", value, err)
		}
		if set.EditConflict() != value {
			t.Fatalf("EditConflict() = %q", set.EditConflict())
		}
	}
	if err := set.SetEditConflict("bogus"); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("SetEditConflict(bad) error = %v", err)
	}
}

func TestChangeNotifications(t *testing.T) {
	t.Parallel()

	var mu sync.Mutex
	changes := make([]Change, 0, 4)
	callback := func(change Change) {
		mu.Lock()
		changes = append(changes, change)
		mu.Unlock()
	}

	set, err := New(Options{OnChange: callback})
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	set.SetBroadcastProtected(false)
	_ = set.SetAIApproval(ApprovalDeny)
	set.SetTunnelExposure(true)
	_ = set.SetEditConflict("skip")
	_ = set.AddDangerousRule("custom-delete")

	mu.Lock()
	defer mu.Unlock()
	if len(changes) != 5 {
		t.Fatalf("changes = %+v, want 5", changes)
	}
	fields := make(map[string]struct{}, len(changes))
	for _, change := range changes {
		fields[change.Field] = struct{}{}
	}
	for _, field := range []string{"broadcast_protected", "ai_approval", "tunnel_exposure", "edit_conflict", "dangerous_rule"} {
		if _, ok := fields[field]; !ok {
			t.Fatalf("missing change for %s", field)
		}
	}
}

func TestSessionApprovals(t *testing.T) {
	t.Parallel()

	set := Default()
	if got := set.CanUseAI("shell", false); got != DecisionConfirm {
		t.Fatalf("before remember = %q", got)
	}
	if err := set.RememberSessionApproval("shell"); err != nil {
		t.Fatalf("RememberSessionApproval() error = %v", err)
	}
	if got := set.CanUseAI("shell", false); got != DecisionAllow {
		t.Fatalf("after remember = %q", got)
	}
	if got := set.CanUseAI("exec_command", false); got != DecisionConfirm {
		t.Fatalf("other tool = %q", got)
	}
	if err := set.RememberSessionApproval(" "); !errors.Is(err, ErrInvalidPolicy) {
		t.Fatalf("RememberSessionApproval(empty) error = %v", err)
	}

	set.ClearSessionApprovals()
	if got := set.CanUseAI("shell", false); got != DecisionConfirm {
		t.Fatalf("after clear = %q", got)
	}

	_ = set.SetAIApproval(ApprovalDeny)
	if got := set.CanUseAI("shell", false); got != DecisionDeny {
		t.Fatalf("deny overrides memory: %q", got)
	}
}
