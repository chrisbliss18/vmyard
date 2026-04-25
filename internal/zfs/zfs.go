package zfs

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// Exists reports whether a dataset exists.
func Exists(dataset string) bool {
	return sudo("zfs", "list", dataset).Run() == nil
}

// CreateZvol creates a zvol with a fixed set of properties tuned for VM disks.
func CreateZvol(dataset, size string) error {
	return runSudo("zfs", "create",
		"-V", size,
		"-o", "volblocksize=16K",
		"-o", "compression=zstd",
		"-o", "logbias=latency",
		"-o", "sync=standard",
		dataset)
}

// DestroyRecursive removes a dataset and any descendants (incl. snapshots).
func DestroyRecursive(dataset string) error {
	return runSudo("zfs", "destroy", "-r", dataset)
}

// Snapshot creates name@snap.
func Snapshot(dataset, snap string) error {
	return runSudo("zfs", "snapshot", dataset+"@"+snap)
}

// ListSnapshots returns snapshot short names for a dataset (e.g. "pre-upgrade").
func ListSnapshots(dataset string) ([]string, error) {
	out, err := sudo("zfs", "list", "-H", "-t", "snapshot", "-o", "name", "-r", dataset).Output()
	if err != nil {
		return nil, fmt.Errorf("zfs list snapshots: %w", err)
	}
	var names []string
	prefix := dataset + "@"
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, prefix) {
			names = append(names, strings.TrimPrefix(line, prefix))
		}
	}
	return names, nil
}

// Clone creates a new dataset from a snapshot (linked).
func Clone(snapshot, dest string) error {
	return runSudo("zfs", "clone", snapshot, dest)
}

// Rollback rolls back a dataset to a snapshot, discarding newer snapshots.
func Rollback(dataset, snap string) error {
	return runSudo("zfs", "rollback", "-r", dataset+"@"+snap)
}

// SendRecv does a full `zfs send` piped into `zfs receive` for a full clone.
func SendRecv(srcSnapshot, dest string) error {
	r, w, err := os.Pipe()
	if err != nil {
		return err
	}
	sendCmd := sudo("zfs", "send", srcSnapshot)
	recvCmd := sudo("zfs", "receive", dest)
	sendCmd.Stdout = w
	recvCmd.Stdin = r
	var sendErr, recvErr bytes.Buffer
	sendCmd.Stderr = &sendErr
	recvCmd.Stderr = &recvErr

	if err := recvCmd.Start(); err != nil {
		r.Close()
		w.Close()
		return fmt.Errorf("zfs receive start: %w", err)
	}
	if err := sendCmd.Start(); err != nil {
		r.Close()
		w.Close()
		_ = recvCmd.Process.Kill()
		_ = recvCmd.Wait()
		return fmt.Errorf("zfs send start: %w", err)
	}

	// The child processes now each hold their own copies of the pipe fds;
	// close ours so readers/writers see EOF when senders/recvs finish.
	w.Close()
	r.Close()

	sendWaitErr := sendCmd.Wait()
	recvWaitErr := recvCmd.Wait()
	if sendWaitErr != nil {
		return fmt.Errorf("zfs send: %w: %s", sendWaitErr, sendErr.String())
	}
	if recvWaitErr != nil {
		return fmt.Errorf("zfs receive: %w: %s", recvWaitErr, recvErr.String())
	}
	return nil
}

// ConvertImageToZvol writes a disk image into an existing zvol using qemu-img,
// then relocates the GPT backup header to the end of the (larger) zvol so UEFI
// firmware doesn't reject the disk as corrupt.
//
// Cloud images are sized to the original virtual disk (e.g. 3.5 GiB for Ubuntu
// noble); the zvol is typically much larger. After a raw convert the primary
// GPT still references the old disk size and the backup GPT sits where the
// image ended, leaving the actual end of the device empty. OVMF treats this
// as a corrupt GPT and silently skips the disk during boot enumeration,
// dropping the guest into UiApp / the EFI shell. `sgdisk -e` rewrites the
// primary header and moves the backup to the real end of the device, which
// is harmless for non-GPT images (it no-ops or fails benignly).
func ConvertImageToZvol(srcFile, srcFormat, zvolPath string) error {
	cv := sudo("qemu-img", "convert", "-p", "-f", srcFormat, "-O", "raw", srcFile, zvolPath)
	cv.Stdout = os.Stdout
	cv.Stderr = os.Stderr
	if err := cv.Run(); err != nil {
		return fmt.Errorf("qemu-img convert: %w", err)
	}
	fmt.Println()
	if err := runSudo("sgdisk", "-e", zvolPath); err != nil {
		// Non-GPT images (MBR-only) hit this path; warn but continue.
		fmt.Fprintf(os.Stderr, "warning: sgdisk -e %s failed (non-GPT image?): %v\n", zvolPath, err)
	}
	return nil
}

// DetectFormat returns qemu-img's notion of the image format.
//
// Modern qemu-img (>= ~7.0) includes a `children` array in the JSON output
// describing the protocol driver, and that child has its own `"format"`
// field (e.g. `"file"`). A naive substring search picks up the child's
// format first, which made vmyard pass `-f file` to qemu-img convert and
// wrote the qcow2's raw bytes — qcow2 metadata included — straight onto
// the zvol. Parse the JSON properly and take the top-level `format`.
func DetectFormat(path string) (string, error) {
	out, err := exec.Command("qemu-img", "info", "--output=json", path).Output()
	if err != nil {
		return "", err
	}
	var info struct {
		Format string `json:"format"`
	}
	if err := json.Unmarshal(out, &info); err != nil {
		return "", fmt.Errorf("parse qemu-img info: %w", err)
	}
	if info.Format == "" {
		return "", fmt.Errorf("no top-level format in qemu-img info")
	}
	return info.Format, nil
}

// ZvolPath returns the /dev path for a dataset.
func ZvolPath(dataset string) string {
	return "/dev/zvol/" + dataset
}

func sudo(name string, args ...string) *exec.Cmd {
	full := append([]string{name}, args...)
	return exec.Command("sudo", full...)
}

func runSudo(name string, args ...string) error {
	cmd := sudo(name, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("sudo %s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return nil
}

// Progress: run an external command allowing its stderr/stdout to stream through.
func RunWithOutput(name string, args ...string) error {
	cmd := sudo(name, args...)
	cmd.Stdout = nil // inherits the process's stdout if set later; callers can pass their own
	return cmd.Run()
}
