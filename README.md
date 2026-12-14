```
╻┏  ┏━┓ ╻ ╻ ╻
┣┻┓ ┣━┫ ┃ ┃ ┃
╹ ╹ ┗━┛ ┗━┛ ╹
```

**A friendly terminal dashboard for your Kubernetes clusters.**

[![Release](https://img.shields.io/github/v/release/Anondo/k8ui?display_name=tag&sort=semver)](https://github.com/Anondo/k8ui/releases/latest)
[![CI](https://github.com/Anondo/k8ui/actions/workflows/ci.yml/badge.svg)](https://github.com/Anondo/k8ui/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/Anondo/k8ui/graph/badge.svg)](https://codecov.io/gh/Anondo/k8ui)
[![golangci-lint](https://github.com/Anondo/k8ui/actions/workflows/lint.yml/badge.svg)](https://github.com/Anondo/k8ui/actions/workflows/lint.yml)
[![Go](https://img.shields.io/github/go-mod/go-version/Anondo/k8ui?label=Go)](go.mod)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)
[![Platform](https://img.shields.io/badge/platform-macOS%20%7C%20Linux%20%7C%20Windows-blue)](#how-to-install)

![k8ui demo](docs/demo.gif)

k8ui gives you an overview of your cluster first and lets you drill down from there: nodes and namespaces, then workloads, pods, logs and shells. The keys for the current screen are always on screen, errors say what went wrong, and nothing in your cluster is changed behind your back.

## Features

| Feature | What you get | Keys |
|---|---|---|
| **Overview first** | Nodes and namespaces side by side, with a live `kubectl describe` of the selected one (hide it with `I` for taller lists) | `↑`/`↓`, `Enter` |
| **Namespace view** | Every common resource type with live counts; coloured statuses make crash loops and unready pods stand out | `Enter` on a namespace |
| **Any resource type** | Any type the cluster has, CRDs included (cert-manager Certificates, Argo CD Applications…), with its own columns, live updates, describe, YAML, edit and delete | `:` |
| **Node view** | CPU, memory, disk and pod usage bars, plus the pods running on the node | `Enter` on a node |
| **Live updates** | Lists follow the cluster as it changes, like `kubectl get -w` | `r` reloads everything |
| **Filter** | Narrow any list by any column, ignoring case: `crash` finds crash-looping pods | `/` |
| **Sort** | By meaning: AGE newest first, READY not-ready first, RESTARTS most first, names naturally (`pod-2` before `pod-10`) | `o` / `O`, or click a header |
| **Pod CPU & memory** | Live use of every pod, with its share of the limit (else the request): yellow from 70%, red from 90% | `o` sorts highest first |
| **Workloads to pods** | A Deployment, StatefulSet, DaemonSet, ReplicaSet or Job lists its pods | `Enter` |
| **Logs** | Follow, pause, search, save to a file, previous instance, timestamps, wrapping and a container picker | `l`, then `/` and `S` |
| **Workload logs** | All the pods of a Deployment (or other workload) in one view, each line tagged with its pod, through rollouts | `l` on a workload |
| **Events** | What happened to anything, newest first, warnings in red; a workload's include its pods'. Enter opens the object | `E` on any item, or the Events row |
| **Shell** | A shell in any container (bash, falling back to sh) | `s` |
| **Port-forwarding** | Forward pods and services; forwards keep running while you navigate | `f`, `F` to list them |
| **Secrets & ConfigMaps** | Decoded values; Secrets stay masked until revealed, and copying works while masked | `x` |
| **YAML** | Any object as `kubectl get -o yaml` shows it, with Secret values masked | `y` |
| **Edit YAML** | Edit in your editor like `kubectl edit`, checked on the server and diffed before saving | `e` |
| **Safe actions** | Rollout restart, scale, delete, cordon and drain, each confirmed first | `a`, or `R` `S` `d` `C` `D` |
| **kubectl commands** | A panel listing the kubectl command for everything k8ui runs | `H` |
| **Context switching** | Switch kubeconfig contexts without restarting | `K` |
| **Themes** | 12 named colour themes with a live preview; your pick is remembered | `T` |
| **Mouse** | Click to select, double-click to open, click anything in the Keys box to run it (what you can click is underlined, and lights up under the pointer) | |

<details>
<summary><b>Live updates</b>: what the title tells you</summary>

Lists use Kubernetes watches, so a crashing pod or a finished rollout shows up at once. The title shows a green `●` while live, `⟳ reconnecting…` while a connection recovers, or `polling every 5s` where the cluster doesn't allow watching. Only the screen you're looking at is watched, and `r` reloads everything.
</details>

<details>
<summary><b>Any resource type</b>: open anything with <code>:</code></summary>

Press `:` on any screen (or click it in the Keys box) for every resource type the cluster offers, as `kubectl api-resources` lists them: built-in ones like Events, HPAs, Roles, StorageClasses and PersistentVolumes, and every CRD. Type part of a name, short name or API group (`cert`, `pvc`, `deploy`, `cert-manager.io`) to narrow the list, then press `Enter`.

```
╔══════════════ Open a resource type (4 of 63) /cert ═══════════════╗
║Certificates               cert-manager.io                         ║
║CertificateRequests        cert-manager.io                         ║
║CertificateSigningRequests certificates.k8s.io      cluster-wide   ║
║ClusterIssuers             cert-manager.io          cluster-wide   ║
║Filter: cert                                                       ║
║Namespaced types open in shop                                      ║
╚═══════════════════════════════════════════════════════════════════╝
```

- The list shows the same columns as `kubectl get`, so a CRD's own columns (like READY) appear, and it updates live.
- A namespaced type opens in the namespace you're viewing, or in all namespaces from the overview. If you may not list all namespaces, it opens in your `-n` or context namespace instead.
- Describe, YAML (`y`), edit (`e`) and delete (`d`) work on every type, and types k8ui knows keep their keys, such as logs on pods. Deleting asks for the name, and Nodes and Namespaces can't be deleted.
- If a type goes away while its list is open, such as a CRD being deleted, the title says `type gone` and the list says why; it comes back by itself if the type is created again.
- In a namespace, the last row of the resource types, `: more types…`, opens the same list.
</details>

<details>
<summary><b>Pod CPU & memory</b>: what the numbers mean</summary>

Every pod list has CPU and MEM columns right after STATUS, from metrics-server (what `kubectl top pods` shows):

```
NAME          READY STATUS   CPU        MEM         RESTARTS
api-7cd795…   1/1   Running  280m 93%   200Mi 78%   0
worker-0      1/1   Running  50m        96Mi        0
```

- The percentage is of the pod's limit, where CPU gets throttled and memory gets the pod OOMKilled. With no limit it's of the request, and with neither there's no percentage.
- It turns yellow from 70% and red from 90%, like the node usage bars, and sorting (`o`) puts the highest first.
- The numbers refresh with `--refresh` (every 5s by default), only for the list on screen.
- Without metrics-server, or without permission to read it, the columns show `–` and the title says why (e.g. `not allowed` or `metrics-server not installed`), once.
- On a narrow terminal, any list's columns that don't fit are counted on its bottom border (`3 more columns →`); `←`/`→` scroll to them.
</details>

<details>
<summary><b>Logs</b>: search, save, and a whole workload at once</summary>

Press `l` on a workload to follow all its pods together, like `kubectl logs -l app=api --prefix -f`:

```
╔══════════ Logs: deployment/api · 3 pods · following · /timeout (12 of 3400) ═══╗
║[ckjwt] GET /orders 504 upstream timeout after 30s                              ║
║[x9k2p] GET /cart 504 upstream timeout after 30s                                ║
║[n3wpd] — new pod —                                                             ║
║[ckjwt] — pod deleted —                                                         ║
╚════════════════════════════════════════════════════════════════════════════════╝
```

- Each line starts with the end of its pod's name. The pods' last 100 lines come first, in time order, then new lines as they arrive.
- New pods join as a rollout starts them, and deleted ones are marked. Up to 20 pods are followed, each from its default container; the title says if there are more.
- `/` shows only the lines containing what you type, ignoring case, and keeps doing so for new lines, like `| grep -i`. `Esc` shows all lines again.
- `S` saves the lines as shown to a file: without colours, only the matching ones while searching, with timestamps if shown. It suggests `./<pod>-<date>-<time>.log`, asks before replacing a file, and says if older lines were dropped (k8ui keeps the last 10,000).
- `t` shows or hides timestamps without reconnecting; `p` on a pod's logs shows the previous instance, e.g. after a crash.
</details>

<details>
<summary><b>Events</b>: why something won't start</summary>

Press `E` on any item for its events, like the end of `kubectl describe`, or pick **Events** under a namespace's resource types for all of its events:

```
╔═════════ Events of deployment/api and its pods · 1 warning (3) ═════════╗
║LAST SEEN ▲ TYPE    REASON            OBJECT               MESSAGE       ║
║12s         Warning BackOff           pod/api-7cd7-x2b9q   Back-off res… ║
║2m          Normal  Pulled            pod/api-7cd7-x2b9q   Container im… ║
║3m          Normal  ScalingReplicaSet deployment/api       Scaled up re… ║
╚═════════════════════════════════════════════════════════════════════════╝
┌─────────────────────── Event: pod/api-7cd7-x2b9q ───────────────────────┐
│BackOff: Back-off restarting failed container main in pod api-7cd7-x2b9q │
│first seen 41m ago · last 12s ago · 37 times · from kubelet on node-1    │
└─────────────────────────────────────────────────────────────────────────┘
```

- Newest first, updated live. Warnings are red, and `W` shows only warnings (`kubectl get events --field-selector type=Warning`).
- A Deployment, StatefulSet, DaemonSet, ReplicaSet or Job's events include its pods' (and a Deployment's ReplicaSets'), since a failing rollout's reason is usually on a pod.
- The panel below shows the whole message, how often it happened and who reported it.
- Enter opens the object the event is about, e.g. the crashing pod, where `l`, `s`, `y` and `a` work. `Esc` comes back. If the object has since been deleted, it says so and stays on the events.
- On the overview, `E` on a node shows the node's events and on a namespace everything in it. `:` then `events` lists them across all namespaces.
- Kubernetes keeps events for about an hour by default, so older ones are gone.
</details>

<details>
<summary><b>Safe actions</b>: what asks for what</summary>

- Press `a` on a pod or other resource for what you can do to it: Rollout restart (`R`), Scale (`S`) or Delete (`d`). On a node: Cordon or Uncordon (`C`) and Drain (`D`).
- Every change asks first and shows the context and namespace it will hit.
- Restarts, scaling, and deleting a pod that a controller will replace need only a `y` or the new count. Anything that can't be undone, such as other deletes or scaling to 0, needs the name typed.
- Scaling warns when an autoscaler manages the workload.
- The drain dialog lists the pods it will evict and warns about pods that won't come back, `emptyDir` data that will be lost, and the only schedulable node. Pods with no controller stay on the node unless you tick Force, like `kubectl drain --force`. Evictions respect PodDisruptionBudgets.
- A drain shows its progress and only reports the node drained once the evicted pods are gone. It gives up after 5 minutes, and Esc stops it; either way the node stays cordoned.
- Start with `--read-only` to turn actions off; the title then says `read-only`.
</details>

<details>
<summary><b>Edit YAML</b>: how your changes are protected</summary>

Press `e` on the YAML screen, or in the `a` menu, to edit an object in `$KUBE_EDITOR`, `$EDITOR` or `vi`. Save and quit, and k8ui checks the edit on the server (a dry run), shows the diff, and saves it when you press `y`. A rejected edit reopens with the reason on top and your changes kept; one you aren't allowed to make, or of an object deleted meanwhile, ends with the reason instead. If the object changed meanwhile, nothing is overwritten: the editor reopens on the latest version, listing your changes to redo.
</details>

<details>
<summary><b>kubectl commands</b>: see what k8ui runs</summary>

Press `H` (or click it in the Keys box), or start with `--show-commands`, to dock a panel under the screens that lists the kubectl command equivalent to every call k8ui makes, newest at the bottom, like a SQL client's query log:

```
14:02:11   # context dev
14:02:11 ✓ kubectl version                                          38ms
14:02:12 ● kubectl get pods -n shop --watch                      running
14:03:05 ■ kubectl logs api-0 -n shop -c api -f --tail=500   stopped after 1m02s
14:04:07 ✗ kubectl delete pods redis-0 -n shop   not allowed: you can't delete pods in shop
```

- `✓` done, with how long it took; `✗` failed, with why; `●` running (watches, `logs -f`, port-forwards, shells); `■` stopped.
- Actions show the command you'd type, such as `kubectl scale deployments api -n shop --replicas=3` or `kubectl drain node-1 --ignore-daemonsets`, not the API calls behind them. A command repeated soon after is counted (`×3`) rather than listed again.
- Commands leave out `--context`; a `# context dev` line marks which context the commands after it ran against.
- Secret values never appear. The mouse wheel scrolls back through the last 500 commands.
- It shows the last 6 commands; on a short terminal (under 29 rows) it shrinks, down to the newest one at 24 rows, so the screens above keep their rows.
</details>

<details>
<summary><b>Themes</b>: pick a look</summary>

Press `T` (or click it in the Keys box) to pick a theme. ↑/↓ previews each one beside the list in its own colours, `Enter` applies it and `Esc` keeps the one you have. Your port-forwards, the cluster connection and the kubectl commands panel carry on; k8ui goes back to the overview in the new colours.

| Theme | Look |
|---|---|
| `default` | Your terminal's own colours, as k8ui has always looked |
| `nord`, `dracula`, `gruvbox`, `catppuccin` | The popular editor palettes |
| `solarized-dark`, `solarized-light` | Solarized, for dark and light terminals |
| `mono` | Greyscale |
| `batman`, `ironman`, `doctor-doom`, `captain-america` | Superhero colours |

Themes set colours, borders and how the selected row is drawn. Every named theme is tested for readable contrast. Your pick is saved to the [settings file](#settings-file).

`--theme <name>` uses a theme for one run without saving it. If the settings file can't be read or names an unknown theme, k8ui starts in the default theme and says why in the title.
</details>

## How to install

Every [release](https://github.com/Anondo/k8ui/releases/latest) has ready-made binaries for macOS, Linux and Windows, on Intel/AMD and ARM. Check the install with `k8ui --version`.

### macOS

With [Homebrew](https://brew.sh):

```sh
brew install anondo/tap/k8ui
```

Or download `k8ui_<version>_darwin_arm64.tar.gz` (Apple silicon) or `…_darwin_amd64.tar.gz` (Intel) from the latest release, unpack it, and move `k8ui` somewhere on your `PATH`.

### Linux

With [Homebrew](https://brew.sh/) on Linux:

```sh
brew install anondo/tap/k8ui
```

Or with your package manager, using the `.deb` or `.rpm` from the [latest release](https://github.com/Anondo/k8ui/releases/latest) (`amd64`/`x86_64` or `arm64`/`aarch64`):

```sh
sudo apt install ./k8ui_<version>_amd64.deb      # Debian, Ubuntu
sudo dnf install ./k8ui-<version>-1.x86_64.rpm   # Fedora, RHEL
```

Or download `k8ui_<version>_linux_amd64.tar.gz` (or `…_arm64`), unpack it, and move `k8ui` somewhere on your `PATH`.

### Windows

With [Scoop](https://scoop.sh):

```powershell
scoop bucket add anondo https://github.com/Anondo/scoop-bucket
scoop install k8ui
```

Or download `k8ui_<version>_windows_amd64.zip` (or `…_arm64`) from the latest release, unzip it, and put `k8ui.exe` in a folder on your `PATH`. Run it in Windows Terminal for the best results.

### With Go (any OS)

Requires Go 1.24 or newer:

```sh
go install github.com/Anondo/k8ui@latest
```

This puts the `k8ui` binary in `$(go env GOPATH)/bin`, so make sure that's on your `PATH`.

### From source

```sh
git clone https://github.com/Anondo/k8ui.git
cd k8ui
go build -o k8ui .
./k8ui
```

### Requirements

- macOS, Linux or Windows, in a terminal with mouse support for clicking (most have it).
- A kubeconfig with access to a cluster: the same one `kubectl` uses.
- Optional: [metrics-server](https://github.com/kubernetes-sigs/metrics-server) in the cluster, for live CPU and memory use on the node screen. Without it, k8ui shows requests and limits only.
- Optional: a clipboard tool for copying values: `pbcopy` (macOS), `wl-copy`, `xclip` or `xsel` (Linux), or `clip.exe` (Windows/WSL).

## Getting started

Run it with no arguments to use your current kubeconfig context:

```sh
k8ui
```

k8ui finds your kubeconfig the same way `kubectl` does: `--kubeconfig` first, then `$KUBECONFIG`, then `~/.kube/config`. If your clusters are spread across several files, list them all in `KUBECONFIG` and k8ui merges them:

```sh
export KUBECONFIG="$HOME/.kube/config:$HOME/.kube/aws:$HOME/.kube/hetzner"
```

### Options

| Flag | Default | Description |
|---|---|---|
| `--kubeconfig` | `$KUBECONFIG` or `~/.kube/config` | Kubeconfig file to use |
| `--context` | current context | Kubeconfig context to use |
| `-n`, `--namespace` | the context's namespace | Namespace to use |
| `--refresh` | `5s`, or `refresh` in the [settings file](#settings-file) | How often to poll what can't be watched: node usage, and lists the cluster won't let k8ui watch; at least `1s` (`0`: only on `r`) |
| `--read-only` | off | Only look: no editing, deleting, restarting, scaling or node actions |
| `--show-commands` | off, or as last left with `H` | Start with the panel of kubectl commands k8ui runs open (`H` shows or hides it) |
| `--hide-description` | off, or as last left with `I` | Start with the description panels hidden, giving the lists their rows (`I` shows or hides them) |
| `--theme` | the one picked with `T`, else `default` | Colour theme for this run, not saved (see [Themes](#features)) |
| `-v`, `--version` | | Print the version and exit |

A flag applies to that run only: it beats the settings file and isn't saved to it, so `--show-commands=false` starts without the panel you usually keep open.

### Settings file

k8ui remembers your choices in `~/.k8ui/config.yaml` (`%AppData%\k8ui\config.yaml` on Windows):

```yaml
theme: nord             # T picks it
show-commands: true     # H shows or hides the kubectl commands panel
hide-description: false # I shows or hides the description panels
refresh: 10s            # by hand only: like --refresh (0: only on r)
```

- `T`, `H` and `I` save as you use them, changing only their own line: your comments and other lines stay.
- If the file can't be read or has a bad value, k8ui starts with the defaults and says why in the title, and it never overwrites a file it can't read. If it can't be written, the title says so once, and the change lasts for that run.

### Finding your way around

1. The first screen lists **nodes** and **namespaces**. Use ↑/↓ to select and the description below follows (`I` hides it, and k8ui then stops fetching descriptions). Press **Enter** to open one.
2. In a namespace, pick a resource type on the left and press **Enter** to move to its items. For any other type, CRDs too, press **:** and type part of its name.
3. On a pod, press **l** for logs (on a workload, **l** follows all its pods' logs together and **Enter** lists them), **s** for a shell, **f** to port-forward or **y** for YAML. On anything, **E** shows its events: start there when something won't run. On a Secret or ConfigMap, press **x** to see its values. Press **a** on any item for its actions, such as Restart, Scale or Delete, or on a node to cordon or drain it.
4. Press **Esc** to go back.

Every screen shows its main keys in the Keys box. Press **?** to see them all.

### Keys that work everywhere

| Key | Action |
|---|---|
| `Tab` / `Shift+Tab` | Next / previous panel |
| `↑`/`↓`, `j`/`k` | Move in a list, or scroll a text panel |
| `Home`/`End`, `g`/`G` | First / last row or line |
| `PgUp`/`PgDn`, `Ctrl+B`/`Ctrl+F` | Page up / down (dialogs: arrows, `Home`/`End` and `PgUp`/`PgDn` only) |
| `Esc` | Back, or close a dialog |
| `r` / `Ctrl+R` | Reload everything now |
| `:` | Open any resource type, CRDs too |
| `F` | Port-forwards |
| `K` | Switch kubeconfig context (stops port-forwards) |
| `H` | Show / hide the kubectl commands k8ui runs (saved for next time) |
| `I` | Show / hide the description panels (saved for next time) |
| `T` | Pick a colour theme (saved for next time) |
| `?` | All keys for this screen |
| `q` / `Q` | Quit (stops port-forwards) |

## Contributing

Contributions are welcome, from bug reports to new features.

### Reporting bugs and asking for features

- **Bugs:** open an issue with the steps to reproduce, what you expected, and what happened instead. Include the output of `k8ui --version`, your Kubernetes version, your OS and your terminal. A screenshot helps for anything visual.
- **Features and larger changes:** please open an issue to discuss them before writing code. k8ui deliberately aims to be the friendly, safe-by-default option rather than matching every feature of other tools, so it's worth agreeing on the approach first.

### Development setup

1. Install Go 1.24 or newer and fork and clone the repository.
2. Build and run it with `go build -o k8ui . && ./k8ui`.
3. Work against a local cluster, never production. For example, `kind create cluster`, or run `./demo/record.sh`, which creates a `k8ui-demo` kind cluster with sample workloads. Delete it afterwards with `kind delete cluster --name k8ui-demo`.

### Before opening a pull request

- Run the same checks CI runs (CI also runs the tests on macOS and Windows):
  ```sh
  gofmt -l .
  go vet ./...
  go test -race ./...
  golangci-lint run   # v2, configured in .golangci.yml
  ```
- Add or update tests for the behaviour you change. Bug fixes should come with a test that fails without the fix.
- Keep pull requests focused: one feature or fix per PR, in small commits. Commit messages follow the `type(scope): summary` style used in the history, for example `feat(logs): add search` or `fix: keep selection on refresh`.
- For UI changes, keep the Keys box and the `?` help in sync with the new keys, and add a screenshot or short GIF to the PR.
- Anything that changes cluster state (deleting, scaling, restarting and so on) must ask for confirmation first.
- If the change affects what the demo shows, regenerate it with `./demo/record.sh` (needs Docker, `kind` and `vhs`).

### Releasing (maintainers)

Push a version tag from `main`, e.g. `git tag v0.2.0 && git push origin v0.2.0`. The [release workflow](.github/workflows/release.yml) checks the tag is on `main`, runs the tests, and has [GoReleaser](https://goreleaser.com) build the binaries and packages, write the changelog from the commit messages, publish the GitHub Release, and update the Homebrew tap and the Scoop bucket. To try the build locally without publishing anything: `goreleaser release --snapshot --clean`.

By contributing, you agree that your contributions are licensed under the project's [MIT License](LICENSE).

## License

[MIT](LICENSE) © Ahmad Ananda Anabil (Anondo)
