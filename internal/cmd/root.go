package cmd

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"
	"sync"
	"time"

	ctui "github.com/Anondo/k8ui/cluster/delivery/tui"
	cusecase "github.com/Anondo/k8ui/cluster/usecase"
	"github.com/Anondo/k8ui/domain"
	"github.com/Anondo/k8ui/internal/cmdlog"
	"github.com/Anondo/k8ui/internal/config"
	"github.com/Anondo/k8ui/internal/service"
	"github.com/Anondo/k8ui/internal/ui/cmdpanel"
	"github.com/Anondo/k8ui/internal/ui/nav"
	"github.com/Anondo/k8ui/internal/ui/theme"
	"github.com/Anondo/k8ui/internal/ui/themepicker"
	rtui "github.com/Anondo/k8ui/resources/delivery/tui"
	rusecase "github.com/Anondo/k8ui/resources/usecase"
	"github.com/go-logr/logr"
	"github.com/rivo/tview"
	"github.com/spf13/cobra"
	"k8s.io/klog/v2"
)

// logo is k8ui's three-line wordmark, shown at the top of --help.
const logo = `╻┏  ┏━┓ ╻ ╻ ╻
┣┻┓ ┣━┫ ┃ ┃ ┃
╹ ╹ ┗━┛ ┗━┛ ╹`

var rootCMD = &cobra.Command{
	Use:           "k8ui",
	Short:         "Dashboard for your k8s cluster",
	Long:          logo + "\n\nDashboard for your k8s cluster",
	SilenceUsage:  true, // don't dump usage on runtime errors
	SilenceErrors: true, // Execute prints the error once
	PreRunE:       checkFlags,
	RunE:          k8ui,
}

// minRefresh is the shortest --refresh allowed, so polling can't flood the API server; 0 turns it off.
const minRefresh = time.Second

// checkFlags rejects flag values that parse but can't be used, before any UI starts.
func checkFlags(*cobra.Command, []string) error {
	if _, ok := theme.Get(themeName); themeName != "" && !ok {
		return fmt.Errorf("invalid argument %q for \"--theme\" flag: pick one of %s", themeName, strings.Join(theme.Names(), ", "))
	}
	if refreshInterval != 0 && refreshInterval < minRefresh {
		return fmt.Errorf("invalid argument %q for \"--refresh\" flag: must be 0 (off) or at least %s\nrun 'k8ui --help' to see the flags", refreshInterval, minRefresh)
	}
	return nil
}

// k8sOpts holds the kubeconfig flag values.
var k8sOpts service.Options

// refreshInterval is how often to poll what can't be watched, like node usage (0 disables); lists are live.
var refreshInterval time.Duration

// readOnly hides every action that changes the cluster (edit, delete, restart, scale, node actions).
var readOnly bool

// themeName is the --theme flag: a theme for this run, overriding the saved one ("" uses the saved one).
var themeName string

// showCommands shows the kubectl commands panel; H toggles it, and the choice survives a context switch.
var showCommands bool

// hideDescription hides the screens' description panels; I toggles it, and the choice survives a context switch.
var hideDescription bool

// commandHistory is how many kubectl commands the panel keeps.
const commandHistory = 500

// quietKlog silences klog once.
var quietKlog sync.Once

// newApp creates the application for each run; tests replace it to run on a simulated screen.
var newApp = tview.NewApplication

func init() {
	// k8ui --version (or -v) prints e.g. "k8ui v0.1.0 (commit 1a2b3c4, built 2026-12-01)".
	rootCMD.Version = versionString()
	rootCMD.SetVersionTemplate("k8ui {{.Version}}\n")

	f := rootCMD.PersistentFlags()
	f.DurationVar(&refreshInterval, "refresh", 5*time.Second, "how often to poll what can't be watched live, like node usage, e.g. 2s or 1m; at least 1s (0 disables)")
	f.StringVar(&k8sOpts.Kubeconfig, "kubeconfig", "", "path to the kubeconfig file (default: $KUBECONFIG or ~/.kube/config)")
	f.StringVar(&k8sOpts.Context, "context", "", "kubeconfig context to use (default: current-context)")
	f.StringVarP(&k8sOpts.Namespace, "namespace", "n", "", "namespace to use (default: the context's namespace)")
	// A mistyped flag points to --help, which lists them.
	rootCMD.SetFlagErrorFunc(func(_ *cobra.Command, err error) error {
		return fmt.Errorf("%w\nrun 'k8ui --help' to see the flags", err)
	})

	f.BoolVar(&readOnly, "read-only", false, "only look: no editing, deleting, restarting, scaling or node actions")
	f.BoolVar(&showCommands, "show-commands", false, "start with the panel of kubectl commands k8ui runs open (H shows or hides it)")
	f.BoolVar(&hideDescription, "hide-description", false, "start with the description panels hidden, giving the lists their rows (I shows or hides them)")
	flagGiven = f.Changed // the parsed flags are these same ones, so they know which were given

	f.StringVar(&themeName, "theme", "", "colour theme for this run: "+strings.Join(theme.Names(), ", ")+" (default: the one picked with T, else default)")
}

func k8ui(cmd *cobra.Command, args []string) error {

	// Client libraries log through klog to stderr, which would draw over the TUI. Once per process: a
	// watch from an earlier run may still be winding down, reading the logger.
	quietKlog.Do(func() { klog.SetLogger(logr.Discard()) })

	// Each context switch rebuilds the whole UI for the new cluster; runApp returns the context to switch to.
	opts, prev := k8sOpts, k8sOpts
	switching := false
	notice := applySettings()

	// One history across context switches, each run marked with its context.
	rec := cmdlog.New(commandHistory)

	for {
		next, err := runApp(opts, notice, rec)

		switch {
		case err != nil && switching:
			// The chosen context couldn't be loaded: go back to the previous one and say why.
			notice = "[bad]⚠ couldn't switch to " + tview.Escape(opts.Context) + ": " + tview.Escape(shorten(err.Error(), 90)) + "[-]"
			opts, switching = prev, false
		case err != nil:
			return err
		case next == "":
			return nil
		default:
			prev = opts
			opts.Context = next
			opts.Namespace = "" // use the new context's own namespace
			switching = true
			notice = "[good]✓ switched to context " + tview.Escape(next) + "[-]"
		}
	}
}

// flagGiven reports whether a flag was given on the command line (set in init); tests replace it.
var flagGiven func(name string) bool

// applySettings applies the saved settings, under any flag given for them: the theme, the two panels and the refresh interval; it returns a notice for any it couldn't use.
func applySettings() string {

	theme.Apply(theme.Default)
	if t, ok := theme.Get(themeName); ok {
		theme.Apply(t)
	}

	c, err := config.Load()
	if err != nil {
		return "[warn]⚠ " + tview.Escape(settingsPath()) + " " + tview.Escape(shorten(err.Error(), 60)) + ": using the defaults[-]"
	}

	var notices []string
	if t, ok := theme.Get(c.Theme); themeName == "" && c.Theme != "" {
		if ok {
			theme.Apply(t)
		} else {
			notices = append(notices, "[warn]⚠ no theme "+tview.Escape(shorten(c.Theme, 30))+" ("+tview.Escape(settingsPath())+"): using default; T picks one[-]")
		}
	}

	if c.ShowCommands != nil && !flagGiven("show-commands") {
		showCommands = *c.ShowCommands
	}
	if c.HideDescription != nil && !flagGiven("hide-description") {
		hideDescription = *c.HideDescription
	}
	if c.Refresh != "" && !flagGiven("refresh") {
		saved := string(c.Refresh)
		d, err := time.ParseDuration(saved)
		switch {
		case err != nil:
			notices = append(notices, "[warn]⚠ refresh "+tview.Escape(shorten(saved, 20))+" ("+tview.Escape(settingsPath())+") isn't a duration like 10s: using "+refreshInterval.String()+"[-]")
		case d < 0 || (d > 0 && d < minRefresh):
			notices = append(notices, "[warn]⚠ refresh "+tview.Escape(shorten(saved, 20))+" ("+tview.Escape(settingsPath())+") must be 0 or at least "+minRefresh.String()+": using "+refreshInterval.String()+"[-]")
		default:
			refreshInterval = d
		}
	}

	return strings.Join(notices, " · ")
}

// saveFailed is set once saving a panel's state has failed, so the reason shows once, not on every toggle.
var saveFailed bool

// remember reports a failed save of a panel's state through notify, the first time only.
func remember(notify func(string), err error) {
	if err == nil || saveFailed {
		return
	}
	saveFailed = true
	notify("[warn]⚠ not saved for next time: " + tview.Escape(settingsPath()) + " " + tview.Escape(shorten(err.Error(), 60)) + "[-]")
}

// settingsPath is the settings file for messages, with the home folder as ~.
func settingsPath() string {
	path, _ := config.Path()
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(path, home) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}

// runApp runs the UI for one kubeconfig context until quit (returns "") or a context switch (returns its name).
func runApp(opts service.Options, notice string, rec *cmdlog.Recorder) (string, error) {

	svc, err := service.NewK8s(opts)
	if err != nil {
		return "", err
	}
	k8sService := service.Recorded(svc, rec)

	clusterUsecase := cusecase.NewCluster(k8sService)
	forwardUsecase := rusecase.NewForwards(k8sService)

	// Port-forwards run in the background; quitting k8ui (or switching context) stops them, a new theme doesn't.
	defer forwardUsecase.StopAll()

	clusterInfo, err := clusterUsecase.Info()
	if err != nil {
		return "", err
	}

	// Commands are short (no --context), so say which context they ran against.
	rec.Note("context " + clusterInfo.CurrentContext)

	deps := rtui.Deps{
		Resources: rusecase.NewResources(k8sService),
		Nodes:     rusecase.NewNodes(k8sService),
		Logs:      rusecase.NewLogs(k8sService),
		Data:      rusecase.NewData(k8sService),
		Forwards:  forwardUsecase,
		Shell:     rusecase.NewShell(k8sService),
		Context:   clusterInfo.CurrentContext,
		Namespace: clusterInfo.SelectedNamespace,
		Poll:      refreshInterval,
	}
	if !readOnly {
		deps.Actions = rusecase.NewActions(k8sService)
	}

	// A new theme rebuilds the UI in its colours; the connection, port-forwards and command history carry on.
	for {
		next, rethemed, err := runUI(clusterUsecase, deps, rec, notice)
		if err != nil || rethemed == "" {
			return next, err
		}
		notice = rethemed
	}
}

// runUI builds the screens and runs them until quit, a context switch (returns its name) or a new theme (returns the notice saying so).
func runUI(clusterUsecase domain.ClusterUsecase, deps rtui.Deps, rec *cmdlog.Recorder, notice string) (string, string, error) {

	clusterDelivery := ctui.NewCluster(clusterUsecase)

	clusterInfoBox, err := clusterDelivery.ClusterInfo()
	if err != nil {
		return "", "", err
	}

	app := newApp()
	navigator := nav.New(app, clusterInfoBox, refreshInterval)
	defer navigator.Close()

	// The kubectl commands panel docks under the screens.
	panel := cmdpanel.New(rec)
	navigator.SetDock(panel.Primitive(), cmdpanel.Height)
	navigator.ShowDock(showCommands)
	go panel.Watch(navigator.Context(), navigator.Queue)
	navigator.ShowDetails(!hideDescription)

	// Cluster Info shows the namespace being viewed (kubeconfig's when none).
	navigator.OnNamespaceChange(clusterDelivery.SetNamespace)

	// SetRoot first: it resets focus, and Push sets the first screen's focus.
	app.SetRoot(navigator.Root(), true).EnableMouse(true)

	// Load cluster data in the background so the UI shows up immediately.
	go clusterDelivery.LoadVersion(navigator.Queue, nil)

	// Refreshes reload the version too: r always, auto-refresh while it's unreachable.
	navigator.OnRefresh(func(manual bool) {
		var track func() func(error)
		if manual {
			track = navigator.Track
		}
		clusterDelivery.Refresh(manual, navigator.Queue, track)
	})

	if readOnly {
		navigator.SetMode("[warn]read-only[-]")
	}

	// Forward changes update the title badge and show notices, whatever screen is open; forwards from before a new theme show at once.
	unsubscribe := deps.Forwards.Subscribe(func(f domain.Forward) {
		navigator.Queue(func() { rtui.OnForwardEvent(navigator, deps, f) })
	})
	defer unsubscribe()
	rtui.ShowForwardsBadge(navigator, deps)

	navigator.SetGlobalHelp(globalHelp())

	// F opens the Port-forwards screen from anywhere.
	navigator.BindKey('F', func() {
		if navigator.TopName() != rtui.ForwardsScreenName {
			navigator.Push(rtui.ForwardsScreen(navigator, deps))
		}
	})

	// : opens any resource type the cluster has, CRDs included.
	navigator.BindKey(':', func() { rtui.OpenKindPicker(navigator, deps) })

	// H shows or hides the kubectl commands panel.
	navigator.BindKey('H', func() {
		showCommands = !navigator.DockShown()
		navigator.ShowDock(showCommands)
		remember(navigator.Notify, saveShowCommands(showCommands))
	})

	// I shows or hides the screens' description panels; on a screen without one, a notice says what changed.
	navigator.BindKey('I', func() {
		hideDescription = navigator.DetailsShown()
		navigator.ShowDetails(!hideDescription)
		if top := navigator.Top(); top == nil || top.Details == nil {
			state := "[muted]description panels shown[-]"
			if hideDescription {
				state = "[muted]description panels hidden · I shows them[-]"
			}
			navigator.Notify(state)
		}
		remember(navigator.Notify, saveHideDescription(hideDescription))
	})

	// T picks a theme: it's saved for next time, and the UI is rebuilt in it.
	rethemed := ""
	navigator.BindKey('T', func() {
		themepicker.Show(navigator, func(t theme.Theme) {
			theme.Apply(t)
			rethemed = "[good]✓ theme " + t.Name + "[-]"
			if err := saveTheme(t.Name); err != nil {
				rethemed = "[warn]⚠ theme " + t.Name + ", not saved: " + tview.Escape(settingsPath()) + " " + tview.Escape(shorten(err.Error(), 60)) + "[-]"
			}
			navigator.Stop()
		})
	})

	// K switches kubeconfig context (c is copy on the values and YAML screens): the UI is rebuilt for the chosen one.
	switchTo := ""
	navigator.BindKey('K', func() {

		warning := ""
		if n := runningForwards(deps); n > 0 {
			warning = fmt.Sprintf("[warn]switching stops %d port-forward(s)[-]", n)
		}

		clusterDelivery.ContextPicker(navigator, warning, func(name string) {
			switchTo = name
			navigator.Stop()
		})
	})

	navigator.Push(rtui.MainScreen(navigator, deps))

	if notice != "" {
		navigator.Notify(notice)
	}

	if err := app.Run(); err != nil {
		return "", "", runError(err)
	}

	return switchTo, rethemed, nil
}

// saveTheme records the chosen theme in the settings file (a var so tests can see it).
var saveTheme = config.SaveTheme

// saveShowCommands and saveHideDescription record the panels' states; tests replace them.
var (
	saveShowCommands    = config.SaveShowCommands
	saveHideDescription = config.SaveHideDescription
)

// runError explains why the UI couldn't start; with no terminal to draw on, it says what k8ui needs.
func runError(err error) error {
	var pathErr *fs.PathError
	if errors.As(err, &pathErr) && pathErr.Path == "/dev/tty" {
		return fmt.Errorf("k8ui needs an interactive terminal: run it in a terminal window, not from a script, cron job or CI step without one (%v)", err)
	}
	return fmt.Errorf("failed to run app: %v", err)
}

// shorten cuts s to at most max runes so title notices stay readable.
func shorten(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max-1]) + "…"
}

// runningForwards counts port-forwards that are starting or active.
func runningForwards(deps rtui.Deps) int {
	count := 0
	for _, f := range deps.Forwards.List() {
		if f.Status == domain.ForwardActive || f.Status == domain.ForwardStarting {
			count++
		}
	}
	return count
}

// globalHelp lists the keys that work on every screen, for the ? popup.
func globalHelp() string {

	polled := "only on r (--refresh 0)"
	if refreshInterval > 0 {
		polled = "every " + refreshInterval.String()
	}

	return "" +
		"[accent]Global[-]\n" +
		"  Tab / ⇧Tab     Next / previous panel\n" +
		"  ↑/↓ j/k        Move in a list, or scroll a text panel\n" +
		"  Home/End g/G   First / last row or line\n" +
		"  PgUp/PgDn      Page up / down (also Ctrl+B / Ctrl+F)\n" +
		"                 In dialogs only the arrows, Home/End and PgUp/PgDn\n" +
		"  r / Ctrl+R     Reload everything now (lists update live: a green ●)\n" +
		"                 Node usage is polled " + polled + "\n" +
		"  Esc            Back, or close a dialog\n" +
		"  :              Open any resource type, CRDs too (type to find it)\n" +
		"  F              Port-forwards\n" +
		"  K              Switch kubeconfig context (stops port-forwards)\n" +
		"  H              Show / hide the kubectl commands k8ui runs (saved)\n" +
		"  I              Show / hide the description panels (saved)\n" +
		"  T              Pick a colour theme (saved for next time)\n" +
		"  ?              This help\n" +
		"  q / Q          Quit (stops port-forwards)\n" +
		"  Click          Select a row or focus a panel\n" +
		"  Double-click   Same as Enter on that row\n" +
		"  Keys box       Click a key or its name to use it (not Quit)\n"
}

// Execute ...
func Execute() {
	if err := rootCMD.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err.Error())
		os.Exit(1)
	}
}
