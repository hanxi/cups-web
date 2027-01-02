# Printer drivers

In AIO and split deployments, manage drivers in the Web admin interface or the CUPS container. For external CUPS, install drivers on the print server. Try driverless printing first for IPP Everywhere devices.

In AIO and split deployments, administrators can use **Administration → Printer management → Add printer → Add Windows shared printer** to test SMB access, select a driver and add a queue. See the [Windows printer tutorial](windows-shared-printer.md).

## Queue management

Open **Administration → Printer management** as an administrator. Upgrade Web and CUPS Agent together for AIO and split installations. With an external CUPS server and no local device management, maintain queues on the print server.

- **Queues** shows USB detection, CUPS state, reported reasons, unfinished jobs and job acceptance separately. Refresh to rescan. A failed scan leaves USB status unknown. USB detection does not determine network printer availability.
- **Manage queue** lists jobs and lets you pause or resume printing, reject or accept jobs, set the CUPS default and copy a client IPP address. Check the host and port before copying, especially behind a reverse proxy. Pausing allows new submissions. Rejecting leaves existing jobs in place.
- **Edit settings** changes the description, location, sharing, driver and credential-free `ipp`, `ipps`, `socket` or `lpd` address. Install drivers under **Drivers** before searching local models. Changing the driver or address pauses printing. For Raw queues only send a test label after confirming TSPL support. Use vendor tools for other Raw devices.
- **Delete queue** requires confirmation. Resolve pending jobs under **Print → CUPS jobs** and remove or reassign linked schedules, including disabled ones. Check the linked personal preset count. Deleting breaks client connections and preset owners must choose another printer. Rebind instead when moving sockets.

### Replacing a USB hub

1. Connect all devices, refresh status and check sockets and queue names under **USB topology**. A missing device could also be unplugged or powered off.
2. Choose **Rebind port** for one queue or **Rebind queues** for several. Only matching original USB URIs qualify. Select physical sockets manually and skip uncertain entries. Batch rebinding only allows free ports.
   - To swap ports, both printers must be online with exclusive bindings. In **Manage queue → Rebind port**, choose **⇄ Swap with** the other queue. Review both ports and pending jobs, then select **Swap and pause both**. Both queues pause before their device addresses change. If a write fails, the server attempts to restore the original bindings. Check both ports before resuming manually.
3. Review old and new ports and pending jobs. The server rescans for each change and updates DeviceURI in place, preserving queue names, drivers, sharing and client connections. Each change has its own result. A failure leaves earlier successful changes in place.
4. Changed queues stay paused. Verify media and pending jobs before resuming and testing each printer. If an update fails after pausing, refresh and check whether the queue is still paused.

### Backup and restore

Export JSON under **Backup and restore**. Keep it private, as it includes addresses, serial numbers, descriptions, locations, sharing, default markers and driver model labels. It excludes driver packages, PPD contents, jobs, credentials and the Web database. SMB, authenticated and unsupported network addresses are hidden and cannot be recreated from this file.

Preview a JSON file of up to 1 MiB and confirm each queue individually. Existing queues keep their driver by default. New ones require an installed model, Raw or a compatible IPP Everywhere device. Check USB sockets and confirm the default if needed. Verify job acceptance and resume printing after restoring.

## USB port binding

With the patched USB backend in this project's AIO or split CUPS image, connect all printers together and scan under **Administration → Printer management → Add printer**. External CUPS servers need equivalent backend support. The option is hidden when port information is unavailable.

- A single printer defaults to a regular USB queue. Select **Bind to USB port** before adding it to use a fixed socket.
- When multiple printers share the same original USB URI, the web interface requires port binding. This also applies when a port queue already exists for that URI and only one printer is online. Name queues by socket and test each separately.
- Existing queues stay unchanged until you select **Manage queue → Rebind port** to bind the original queue to a physical socket.

For example, `usb://TSC/TTP-244?serial=000001&port=1-2.1` identifies socket 1 on the hub attached to port 2 of bus 1. Both port and device URI must match. Jobs wait when the target is offline. Swapping identical printers keeps jobs tied to the socket. If bus numbering, hub wiring or the device URI changes after reboot or reconnection, verify the ports and rebind affected queues. Check device identity if the original USB URI changes. Binding affects printing only. Scanner selection stays unchanged.

## Install and remove

List available drivers and replace `canon-ufr2` with the matching name. After installation, add a queue in CUPS and print a test page.

```sh
docker compose exec cups driver-list
docker compose exec cups driver-install canon-ufr2
docker compose exec cups driver-list --installed
```

Check that no queue needs the driver before running `docker compose exec cups driver-remove canon-ufr2`.

### Canon inkjet printers: `canon-inkjet`

`canon-inkjet` installs Canon's official IJ inkjet driver `cnijfilter2` 6.90 with **179 model PPDs**: the PIXMA / MAXIFY G (G1020–G7080), GX, GM, TS, TR, MG, MB, E, XK and iB families. Laser models still belong to `canon-ufr2` (imageCLASS / i-SENSYS / imageRUNNER / MF / LBP) and `canon-capt` (LBP2900); the three are separated by model prefix and do not overlap.

```sh
docker compose exec cups driver-install canon-inkjet
docker compose exec cups lpinfo -m | grep -i 'canon-g'
```

- **amd64 and arm64 only.** Canon ships this release as amd64 / arm64 / i386 / mips64el debs; there is no 32-bit ARM binary, so `armhf` returns 3 and you should use driverless (IPP Everywhere) there.
- The package drops four closed-source libraries into `/usr/lib` and 179 PPDs into `/usr/share/ppd` (linked into `/usr/share/cups/model` by its postinst). Those paths fall outside the file-level snapshot whitelist, so the script archives the vendor `.deb` under `packages/` and `restore-drivers` re-runs `dpkg -i` plus the postinst on container recreation.
- The driver is fetched from Canon's CDN (`gdlp01.c-wss.com`) at install time and verified against a SHA-256 constant baked into the script. It **cannot** be mirrored in this repository's `cups-driver` release the way `escpr` is: the package contains closed-source binaries and section 2(1) of the Canon EULA forbids redistribution. Bump `CANON_IJ_URL` and `CANON_IJ_SHA256` in the script's config block together when upgrading.

### Epson inkjet printers on ARM64

The Epson China package (`epson-cn`) is available only on amd64. In AIO and split deployments, look for your model in the built-in ESC/P-R list first. It includes the L805 and L455. For the L14150 or L8050, install **Epson ESC/P-R 2** (`escpr2`) under **Administration → Printer management → Drivers**, then select the matching model when adding the queue.

On amd64, arm64 and armhf, the installer verifies the SHA256 checksum of the prebuilt Debian package and archives it for restoration. No local compilation is needed.

### Upgrading the built-in ESC/P-R driver to 1.8.10: `escpr`

The image ships Debian trixie's `printer-driver-escpr` 1.7.8 (568 PPDs). Install `escpr` for the 1.8.10 build with 622 PPDs, including 54 additional models (PX-M731F, EW-M531F, WF-3920/4920/4930/5930, EP-889A and others).

```sh
docker compose exec cups driver-install escpr
docker compose exec cups driver-list --installed
```

- Requires **glibc ≥ 2.38** (trixie 2.41 or Ubuntu 24.04). On bookworm (2.36) or 22.04 (2.35) the script returns 3 and you keep the built-in 1.7.8.
- The filter's RUNPATH and the wrapper's filter path are both hard-coded to the Debian package locations, so the script purges the image's `printer-driver-escpr` before taking over those files. `remove-escpr.sh` reinstalls the apt package on removal.
- The `cups-driver` release includes the GPL-2.0 driver packages for all three architectures and their [corresponding source code](https://github.com/hanxi/cups-web/releases/download/cups-driver/epson-inkjet-printer-escpr_1.8.10.orig.tar.gz). The full license text is in [LICENSES/GPL-2.0.txt](../../LICENSES/GPL-2.0.txt).

### Lenovo M7650DNF

On amd64 or arm64, install **Lenovo M7650DNF** under **Administration → Printer management → Drivers** or run the command below. The prebuilt Debian package includes [dedicated print and scan drivers](https://github.com/lalasou/Lenovo-M7650DNF-driver) and leaves the system brlaser and SANE drivers in place.

```sh
docker compose exec cups driver-install m7650dnf
```

1. Add a network queue in CUPS and select the **Lenovo M7650DNF** PPD. Use a device URI such as `socket://192.168.1.50:9100`, replacing the example IP with the printer's address. You can also use `ipp`, `ipps` or `lpd`.
2. On the **Scan** page, select **Refresh devices**. CUPS Agent reads IP addresses from queues using this PPD and lists each address once. Make sure the container can reach the scanner on TCP port 54921.
3. The flatbed supports PNG, JPEG and PDF. For PDF, you can select **Confirm each page manually**. The automatic document feeder (ADF) supports PDF only, up to 30 pages per job.

For USB printing with network scanning, or to add extra scanners, set `M7650DNF_SCAN_HOSTS=192.168.1.50,192.168.1.51` in your Compose `.env` file. Separate multiple IP addresses with commas. Recreate the AIO or CUPS container running CUPS Agent and refresh the device list.

## Persistence

The default deployment mounts `.drivers` at `/opt/cups-drivers/data`. Keep this directory and `.etc` when recreating containers. On startup, `restore-drivers` restores each driver in order.

1. Install archived `.deb` files from `packages/` with `dpkg -i` according to `packages.txt`.
2. Restore compiled files, firmware, PPDs and symlinks from `manifest.txt`.

## Web administration

AIO includes CUPS Agent. Split Compose sets `CUPS_AGENT=1` on both services. Update both images and the Compose file together. Web checks administrator access and forwards driver requests to the CUPS container over `/run/cups-agent/agent.sock`. Keep the volume private to these services. Socket access allows root package installation. For external CUPS, leave the agent disabled and install drivers on the print server.

Administrators can upload `.ppd` or `.deb` files within a 64 MiB request limit. Install packages only from trusted sources because `.deb` scripts run during installation.

Installation, removal and automatic setup share one asynchronous task slot. Check the live log and wait for completion before submitting another task. Automatic setup requires a matching PPD or `everywhere`.

## Single-file deployments

The single-file binaries (release artefacts) contain neither the driver installation scripts nor the `driver-install` / `driver-remove` commands; both ship with the container image only. `/api/admin/drivers` returns `capabilities` alongside the list, and the page renders whole sections from those capabilities instead of disabling every button:

- `install` is `false`: the driver table is replaced by an explanation and the two ways out.
- `uploadDeb` is `false`: the upload control accepts `.ppd` only. Installing a `.deb` runs the package scripts as root on the host, so it is off by default. Set `CUPS_DRIVER_HOST_INSTALL=1` to allow it; the endpoint then returns a warning that the package is not covered by the driver snapshot.
- `cupsClient` is `false` (this host lacks `lpinfo` or `lpadmin`): the detection card explains it. `detect` only needs `lpinfo` and the two are checked separately: detection and PPD candidates return 503 when `lpinfo` is missing, queue creation returns 503 when `lpadmin` is missing.

The two ways out:

1. Deploy with the container image (`docker-compose.yml`) to get full one-click installation, removal and `.deb` archive restoration.
2. Point the single-file Web at a CUPS Agent: releases ship `cups-web-agent-<suffix>` (`-tags cups_agent,minimal_fonts`, Linux only). Run it in a container that has CUPS and the driver scripts, set `CUPS_AGENT=1` and `CUPS_WEB_DEPLOYMENT=docker-web` on the Web side, and make both sides agree on `CUPS_AGENT_SOCKET`. The socket defaults to `0600`; relax it with `CUPS_AGENT_SOCKET_MODE` only when needed, because every process that can reach the socket gains root-level driver management. The socket directory must not be writable or traversable by others (use a `0750` directory plus a `0660` socket for group sharing), otherwise the agent refuses to start — the directory mode is what blocks both squatting on the socket path and connections before the mode is tightened. The agent still reports `protocol: 1` on `/v1/capabilities` — released Web builds accept only 1, so bumping it would drop capabilities for an old Web paired with a new agent — and the driver page capabilities come from the agent-side `/api/admin/drivers`.

## Driver script requirements

- Detect the architecture with `dpkg --print-architecture`. Return `0` on success and `3` for unsupported architectures.
- Enforce allowed paths and package ownership during installation, removal and restore. Protect image-supplied CUPS files and preserve symlinks.
- Register one `EXIT` cleanup per build script. `capture-debs` and `restore-drivers` log failures and return `0` so package installation and CUPS startup can proceed.
- A driver may ship an optional removal hook at `scripts/driver/remove-<name>.sh`. `driver-remove` runs it after purging packages and deleting the paths in `manifest.txt`; a failing hook is only logged and never fails the removal.

## Driver downloads and verification

Scripts that fetch assets from GitHub (the driver install scripts `scripts/driver/install-*.sh`, plus `scripts/build/install-cups.sh` which compiles CUPS during the image build) source `scripts/driver/github-download.sh` and call `github_download <url> <destination> <sha256>` instead of a bare `curl` / `wget`:

- Candidates are tried in the order `GITHUB_PROXY` → the built-in public mirrors → GitHub upstream, one attempt each; a slow or failing address hands over to the next. Vendor CDNs (Canon UFR II, the foo2zjs firmware mirrors) never get a mirror prefix. The mirror list lives in `GITHUB_MIRROR_PREFIXES` in `scripts/driver/github-download.sh` and `githubMirrorPrefixes` in `cmd/server/github_mirror.go`; add or retire a mirror in both, `cmd/server/github_mirror_test.go` fails when they drift.
- **The SHA-256 is mandatory**: mirrors are not our infrastructure, and the downloaded files are installed with `dpkg -i` or compiled with `gcc` and then run as root. A mismatch moves on to the next address, and when every candidate fails the script exits non-zero without leaving a partial file.
- Bumping a driver version means updating the SHA-256 constants in the script's configuration block, otherwise installation fails outright. Third-party sources (`Canon-LBP2900B`, `foo2zjs`) are pinned to a commit so an upstream branch moving cannot invalidate the hash.
- `GITHUB_PROXY` looks like `https://mirror.example.com` (placed in front of the original address); `off` / `direct` / `none` uses GitHub upstream only. In container deployments put it in `.env` and `driver-install` passes it through to the install scripts. For the image build pass `docker build --build-arg GITHUB_PROXY=https://mirror.example.com`; without it the built-in public mirrors are used.

## Kyocera ECOSYS M1025d: `kyocera-m1025d`

`kyocera-m1025d` installs the driver for Kyocera GDI / host-based multifunction devices: **printing plus scanning on amd64, printing only on arm64** (armhf and other 32-bit architectures are unsupported, and the script exits 3 with a hint to share the queue over IPP).

```sh
docker compose exec cups driver-install kyocera-m1025d
docker compose exec cups lpinfo -m | grep -i kyocera   # confirm the PPD landed
```

**This repository hosts no Kyocera binary.** Kyocera's driver packages are "All Rights Reserved" with no permission to copy, modify or redistribute, so shipping them in a release would be an infringing redistribution. The installer now downloads them from Kyocera's official channels at install time and verifies both layers (outer-container sha256 plus inner-file md5):

| Component | Official source | Verification |
| --- | --- | --- |
| Printing deb (filter + 11 PPDs) | Kyocera China "domestic Linux driver" page, Aliyun OSS direct link, 512 KB | sha256 `71b5b199…` |
| Scanning driver | Kyocera Europe download centre `SANE_Driver_zip.download.zip`, 32 MB | ZIP sha256 `3076b7ae…` + inner deb md5 `6bf1b5f3…` |

When Kyocera updates a package the check fails loudly and asks you to re-verify against the official page instead of silently installing an unknown binary. Installing implies accepting Kyocera's download terms (the download page carries a "Terms to accept before downloading"); the script only fetches and unpacks — it **never alters the contents of a vendor file**.

Why the vendor filter is mandatory: the M1025d belongs to the GDI family (FS-1020MFP / FS-1025MFP / FS-1040 / FS-1060DN / FS-1120MFP / FS-1125MFP / P1025 / P1025d / M1520h / M1025 / M1025d), which has neither PCL nor PostScript. `pxlmono`, `pcl6`, Gutenprint, foomatic, IPP Everywhere and AirPrint all produce nothing. Only Kyocera's `rastertokpsl` turns CUPS raster into the KPSL stream (output starts with the magic `LSPK`).

What gets installed:

- `rastertokpsl` into `/usr/lib/cups/filter/rastertokpsl` (the PPD's `*cupsFilter` hard-codes that absolute path).
- All 11 PPDs from the official deb into `/usr/share/cups/model/kyocera/` (primary: `Kyocera ECOSYS M1025dGDI.ppd`, `*1284DeviceID` `MDL:ECOSYS M1025d`; the whole family shares one filter).
- **amd64 only**: the official `kyocera-sane_2.2.1511_amd64.deb`, installed **as shipped** with `dpkg -i`, providing SANE scanning.
- **arm64 only**: `qemu-x86_64-static` plus a 34-file minimal amd64 sysroot into `/usr/lib/cups/kyocera-m1025d/`, with the filter becoming a thin `exec` wrapper.

The vendor only ships x86-64 binaries. On arm64 the printing side runs under qemu-user emulation; verified on Ubuntu 20.04 aarch64 / CUPS 2.3.1 — the install self-test passes and a real raster input yields 3212 bytes starting with `LSPK`. The arm64 runtime is the only binary asset in the release, and it is **entirely free software** (qemu GPL-2.0, glibc et al. LGPL-2.1+, libcups Apache-2.0, a few MIT/BSD), shipped with full `LICENSES/` texts and a `SOURCES.txt` mapping every library to its source package and source-retrieval route, so redistributing it is compliant.

Scanning is amd64-only for architectural reasons, not permission ones: `libsane-kyocera.so.1.3.1` is an x86-64 shared object that the `libsane` process `dlopen`s. qemu-user can emulate a standalone executable but cannot inject a foreign-architecture `.so` into an aarch64 process. The script therefore skips the scanning components on arm64 and says so in its output.

Three implementation details of the scanning path, all learned the hard way:

- **The vendor backend is never patched**: the `libsane-kyocera.so.1.3.1` shipped in `kyocera-sane` (md5 `9e9517c0…`) makes `scanimage -L` segfault (rc=139) on some distributions (Debian 13 + sane-backends 1.2.1) once USB device `0482:06ce` is attached. The "fixed backend" floating around is, byte for byte, that same vendor binary with **2 bytes changed** (file offsets 133489/133490, identical build-id) — a modification that violates Kyocera's terms. This driver neither uses nor redistributes it. Whether scanning works depends on your distro and firmware; printing is unaffected.
- **`/etc/sane.d/dll.conf` is backed up before install and restored on uninstall**: the vendor postinst edits it with `sed -i` / `echo >>`, but that file belongs to the image's own `libsane-common` package. Installing the official deb unmodified, then copying dll.conf to `/usr/lib/cups/kyocera-m1025d/dll.conf.bak` (inside the whitelist), lets `remove-kyocera-m1025d.sh` restore it — so a purge neither leaves stale backend lines behind nor lets the file-level snapshot delete the image's own content.
- **The original official deb must be handed to the package-level snapshot**: scanning artefacts (`/etc/sane.d`, `/usr/local/kyocera`, `/usr/lib/sane`) mostly fall outside the file-level whitelist, so only the `DRIVER_PKG_DIR` package archive restores them completely.

Two implementation details worth remembering, both learned the hard way:

- **The runtime must live under `/usr/lib/cups/`**, not `/usr/local/lib`. `driver-install` collects file-level snapshot entries by path-prefix whitelist (`ALLOWED_PREFIXES`), which does not cover `/usr/local/lib`. Put it there and the sysroot never enters the manifest, so after a container rebuild the filter becomes a broken wrapper that cannot find its dynamic linker.
- **That directory must be `chmod a+rX`**. CUPS filters run as the `lp` user; without read access the filter dies with `status 1` and `error_log` only says `Unable to open raster stream - : Broken pipe`, which looks like a ghostscript problem but is really a permission problem.

Known limitation: `cupstestppd` reports 8 `*UIConstraints` that reference an `*InputSlot` option the PPD does not define. CUPS ignores invalid constraints at runtime and printing is unaffected; the PPD's licence terms forbid altering its contents, so they are left as is. `scanimage -A` (option probing) makes the Kyocera backend segfault, so cups-web's automatic scan-option detection does not work with it — set resolution and mode by hand.

Persistence: the PPDs, the filter and the arm64 runtime sit inside the file-level snapshot whitelist; the scanning part relies on the package archive (the original official `kyocera-sane_*.deb`). `restore-drivers` restores both from the manifest and the `packages/` directory after a container rebuild.
