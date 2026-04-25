package cloudinit

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Options configures the generated user-data.
type Options struct {
	VMName         string
	User           string // ignored when NoUser is true
	SSHPubKey      string // file contents; ignored when NoUser is true
	NoUser         bool   // when true, emit `users: []` so no user (not even the distro default) is created
	Timezone       string // optional IANA zone for cloud-init (e.g. "America/New_York"); empty = leave guest default
	PostInstallURL string
	DoUpgrade      bool
}

// BuildSeedISO writes user-data/meta-data into workdir and generates seedPath
// via cloud-localds. Returns the seedPath on success.
func BuildSeedISO(opts Options, workdir, seedPath string) error {
	if opts.VMName == "" {
		return fmt.Errorf("vm name required")
	}
	if !opts.NoUser && opts.SSHPubKey == "" {
		return fmt.Errorf("ssh public key required (or set NoUser)")
	}

	userData := renderUserData(opts)
	metaData := fmt.Sprintf("instance-id: %s-%d\nlocal-hostname: %s\n",
		opts.VMName, time.Now().Unix(), opts.VMName)

	userPath := filepath.Join(workdir, "user-data")
	metaPath := filepath.Join(workdir, "meta-data")

	if err := os.WriteFile(userPath, []byte(userData), 0o644); err != nil {
		return err
	}
	if err := os.WriteFile(metaPath, []byte(metaData), 0o644); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(seedPath), 0o755); err != nil {
		return err
	}
	cmd := exec.Command("cloud-localds", seedPath, userPath, metaPath)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("cloud-localds: %w", err)
	}
	return nil
}

func renderUserData(opts Options) string {
	var b strings.Builder
	b.WriteString("#cloud-config\n")
	fmt.Fprintf(&b, "hostname: %s\n", opts.VMName)
	b.WriteString("manage_etc_hosts: true\n\n")
	b.WriteString("package_update: true\n")
	if opts.DoUpgrade {
		b.WriteString("package_upgrade: true\n")
	}
	b.WriteString("\n")
	if opts.NoUser {
		// Empty list disables all user creation, including the distro's default
		// cloud-image user (e.g. "ubuntu"). A post-install script is expected to
		// set up accounts.
		b.WriteString("users: []\n")
	} else {
		fmt.Fprintf(&b, "users:\n  - name: %s\n", opts.User)
		b.WriteString("    sudo: ALL=(ALL) NOPASSWD:ALL\n")
		b.WriteString("    groups: users,adm,sudo\n")
		b.WriteString("    shell: /bin/bash\n")
		b.WriteString("    ssh_authorized_keys:\n")
		fmt.Fprintf(&b, "      - %s\n", strings.TrimSpace(opts.SSHPubKey))
	}
	b.WriteString("\nssh_pwauth: false\ndisable_root: true\n\n")
	if strings.TrimSpace(opts.Timezone) != "" {
		fmt.Fprintf(&b, "timezone: %s\n\n", strings.TrimSpace(opts.Timezone))
	}
	b.WriteString("packages:\n  - qemu-guest-agent\n  - curl\n\n")
	b.WriteString("runcmd:\n")
	b.WriteString("  - [ systemctl, enable, --now, qemu-guest-agent ]\n")
	b.WriteString("  - [ systemctl, enable, --now, fstrim.timer ]\n")
	if opts.PostInstallURL != "" {
		fmt.Fprintf(&b,
			"  - [ bash, -lc, 'tmpfile=$(mktemp); curl -fsSL %q -o \"$tmpfile\"; chmod +x \"$tmpfile\"; \"$tmpfile\"; rc=$?; rm -f \"$tmpfile\"; exit $rc' ]\n",
			opts.PostInstallURL)
	}
	fmt.Fprintf(&b, "final_message: \"cloud-init finished for %s\"\n", opts.VMName)
	return b.String()
}
