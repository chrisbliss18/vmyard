# vmyard

`vmyard` is a small Linux CLI/TUI for managing KVM/libvirt virtual machines backed by ZFS zvols. It can pull verified cloud images, create cloud-init seed ISOs, define VMs with `virt-install`, list VM state, manage lifecycle actions, and create ZFS/libvirt snapshots.

The tool is intended for a single-host libvirt + ZFS environment. It runs external host tools directly, so review your config before using destructive commands.

## Features

- Interactive Bubble Tea dashboard when run with no arguments.
- Scriptable Cobra CLI for create/list/show/start/stop/destroy flows.
- Curated image catalog with checksum verification.
- Custom catalog entries in `~/.config/vmyard/config.yaml`.
- Cloud-init user, SSH key, timezone, package upgrade, and post-install support.
- ZFS zvol create, snapshot, rollback, linked clone, and full clone support.
- Network selection for host bridges, libvirt networks, direct/macvtap, or no NIC.

## Requirements

- Linux with KVM enabled.
- libvirt and `virsh`.
- `virt-install`.
- `qemu-img`.
- `cloud-localds` from cloud-image-utils or cloud-utils.
- ZFS command line tools.
- `sgdisk` from GPT fdisk.
- `xz` for compressed image inputs.
- Sudo access for ZFS and disk image operations.

## Build

```sh
go build -o vmyard ./cmd/vmyard
```

For local development:

```sh
go test ./...
```

## Configuration

On first run, `vmyard` creates:

```text
~/.config/vmyard/config.yaml
```

Edit that file for your host before creating VMs. The values below are examples, not a required layout:

```yaml
images_dir: /var/lib/vmyard/images
seed_dir: /var/lib/vmyard/seed
zvol_parent: pool/vmyard/zvols
default_bridge: br0
default_user: ubuntu
default_disk: 40G
default_memory_mb: 4096
default_vcpus: 2
default_timezone: UTC
ssh_key_candidates:
  - ~/.ssh/id_ed25519.pub
  - ~/.ssh/id_rsa.pub
  - ~/.ssh/id_ecdsa.pub
custom_catalog: []
```

`zvol_parent` must already exist as a ZFS dataset. `images_dir` should hold downloaded cloud images, and `seed_dir` holds generated cloud-init ISOs.

## Basic Usage

List catalog and local images:

```sh
./vmyard images list
```

Pull a catalog image:

```sh
./vmyard images pull ubuntu-24.04
```

Create a VM:

```sh
./vmyard create demo \
  --image ubuntu-24.04 \
  --disk 40G \
  --memory 4G \
  --vcpus 2 \
  --network bridge:br0 \
  --ssh-key ~/.ssh/id_ed25519.pub
```

Manage VMs:

```sh
./vmyard list
./vmyard show demo
./vmyard start demo
./vmyard stop demo
./vmyard destroy demo
```

Snapshots and clones:

```sh
./vmyard snapshot create demo --type zfs
./vmyard snapshot list demo
./vmyard restore demo snap-20260425-120000
./vmyard clone demo demo-copy --linked
```

Launch the TUI:

```sh
./vmyard
```

## Image Catalog

Built-in catalog entries are compiled into the binary. You can scan distro sources for newer releases and append discovered entries to your local config:

```sh
./vmyard images scan
```

Local custom entries are stored in `custom_catalog` inside `~/.config/vmyard/config.yaml`; they are not part of the repository.

## Safety Notes

- `destroy` can undefine a libvirt domain and delete the matching ZFS zvol.
- ZFS rollback can discard newer snapshots.
- Linked clones depend on the source snapshot until promoted or removed.
- `images pull --url` downloads without checksum verification; prefer catalog entries when possible.

## Repository Hygiene

This repository intentionally excludes local runtime state, downloaded VM images, generated seed ISOs, local config files, and assistant/tool settings.
