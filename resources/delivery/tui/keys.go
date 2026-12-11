package tui

// Each screen has a short Keys box (the essentials) and a full help text shown by ?.
// The help texts list only screen-specific keys; the global keys are appended by the navigator.

// filterHelp describes the / filter every list has.
const filterHelp = "" +
	"  /              Filter the list: any column, any case\n" +
	"                 Enter keeps it · Esc clears it (Esc again goes back)\n"

// Action keys of resource tables; --read-only leaves them out. Pod lists only have Delete.
const (
	actionsMenuHelp = "  a              Actions menu: what you can do to the selected item\n" +
		"  e              Edit its YAML in your editor (shows the diff first)\n"
	deleteHelp     = "  d              Delete, after asking (some need the name typed)\n"
	podActionsHelp = actionsMenuHelp + deleteHelp
	editHelp       = "" +
		"  e              Edit in $KUBE_EDITOR or $EDITOR (else vi). Save and\n" +
		"                 quit; k8ui checks it, shows the diff, saves on y\n"
	nodeActionsHelp = "  a              Actions menu of the selected node or namespace\n" +
		"  C              Cordon or uncordon the node\n" +
		"  D              Drain it: cordon, then evict its pods (asks first)\n" +
		"  e              Edit the selected node's or namespace's YAML\n"
	actionsHelp = actionsMenuHelp +
		"  R              Rollout restart: Deployment, StatefulSet, DaemonSet\n" +
		"  S              Scale a Deployment or StatefulSet\n" +
		deleteHelp
)

// ifActions returns text when actions are enabled (not --read-only).
func ifActions(actions bool, text string) string {
	if actions {
		return text
	}
	return ""
}

// podUsageHelp explains the CPU and MEM columns of pod lists.
const podUsageHelp = "" +
	"  CPU / MEM      Live use, and its % of the limit (else the request);\n" +
	"                 yellow from 70%, red from 90% · needs metrics-server\n"

// sortHelp describes column sorting of resource tables.
const sortHelp = "" +
	"  o              Sort by the next column (letter o, for order;\n" +
	"                 after the last column: server order)\n" +
	"  O              Reverse the sort\n" +
	"  click header   Sort by that column; click again to reverse\n" +
	"                 AGE sorts newest first, READY not-ready first,\n" +
	"                 RESTARTS most first\n" +
	"  ← / →          Scroll to columns cut off (\"3 more columns →\")\n"

// mainKeys is the overview's Keys box; actions adds the a menu.
func mainKeys(actions bool) string {

	yaml := "  y / E     YAML / Events\n"
	if actions {
		yaml = "  y / a / E YAML / Actions / Events\n"
	}

	return "" +
		"  ↑/↓       Select & describe\n" +
		"  Enter     Open node/namespace\n" +
		yaml +
		"  /         Filter\n" +
		"  o / O     Sort / Reverse\n" +
		"  Tab / T   Next panel / Theme\n" +
		"  F / K / H Forwards / Context / Cmds\n" +
		"  : / r / q Types / Refresh / Quit\n" +
		"  [accent]?         All keys[-]\n"
}

// mainHelp is the overview's ? help; actions adds the node actions.
func mainHelp(actions bool) string {
	return "" +
		"[accent]Nodes & Namespaces[-]\n" +
		"  ↑/↓ j/k        Select (the description follows)\n" +
		"  Enter          Open the node or namespace\n" +
		"  y / E          YAML / events of the selected item (a namespace: all)\n" +
		ifActions(actions, nodeActionsHelp) +
		filterHelp +
		sortHelp +
		"\n" +
		"[accent]Description[-]\n" +
		"  ↑/↓ PgUp/PgDn  Scroll\n"
}

// namespaceKeys is the namespace screen's Keys box; actions adds the a menu.
func namespaceKeys(actions bool) string {

	yaml := "  y / E     YAML / Events\n"
	if actions {
		yaml = "  y / a / E YAML / Actions / Events\n"
	}

	return "" +
		"  ↑/↓ Enter Select / open\n" +
		"  l / s     Logs / Shell\n" +
		"  f / x     Port-forward / Values\n" +
		yaml +
		"  /         Filter\n" +
		"  o / O     Sort / Reverse\n" +
		"  Tab / :   Next panel / Types\n" +
		"  Esc / r   Back / Refresh\n" +
		"  [accent]?         All keys[-]\n"
}

// namespaceHelp is the namespace screen's ? help; actions adds the action keys.
func namespaceHelp(actions bool) string {
	return "" +
		"[accent]Resources (left)[-]\n" +
		"  ↑/↓            Pick a resource type (counts refresh live)\n" +
		"  Enter          Go to its items\n" +
		"  /              Filter the resource types\n" +
		"  Events         The namespace's events, newest first\n" +
		"  : more types…  Last row: open any other type, CRDs too (or press :)\n" +
		"\n" +
		"[accent]Items[-]\n" +
		"  ↑/↓ j/k        Select (the description follows)\n" +
		"  Enter          Pods of a workload: Deployment, StatefulSet,\n" +
		"                 DaemonSet, ReplicaSet, Job\n" +
		"  l              Logs of a pod, or of all a workload's pods together\n" +
		"  s              Shell into a pod\n" +
		"  f              Port-forward a pod or service\n" +
		"  x              Values of a Secret (masked) or ConfigMap\n" +
		podUsageHelp +
		"  y              YAML of the selected item\n" +
		eventsHelpLine +
		ifActions(actions, actionsHelp) +
		filterHelp +
		sortHelp +
		"\n" +
		"[accent]Description[-]\n" +
		"  ↑/↓ PgUp/PgDn  Scroll\n"
}

// podListKeys is the Keys box of pod lists (a node's or a workload's pods); actions adds the a menu.
func podListKeys(actions bool) string {
	return "" +
		"  ↑/↓       Select & describe\n" +
		"  l / s     Logs / Shell\n" +
		"  f / y / E Forward / YAML / Events\n" +
		ifActions(actions, "  a         Actions\n") +
		"  /         Filter\n" +
		"  o / O     Sort / Reverse\n" +
		"  Tab / :   Next panel / Types\n" +
		"  Esc / r   Back / Refresh\n" +
		"  [accent]?         All keys[-]\n"
}

// nodeHelp is the node screen's ? help.
func nodeHelp(actions bool) string {
	return "" +
		"[accent]Usage (top)[-]\n" +
		"  CPU and memory: live use (metrics-server), requests and limits\n" +
		"  against allocatable; disk from the kubelet. Bars turn yellow\n" +
		"  at 70% and red at 90%.\n" +
		"\n" +
		podListHelp(actions)
}

// podListHelp is the ? help of pod lists.
func podListHelp(actions bool) string {
	return "" +
		"[accent]Pods[-]\n" +
		"  ↑/↓ j/k        Select (the description follows)\n" +
		"  l              Logs\n" +
		"  s              Shell\n" +
		"  f              Port-forward\n" +
		"  y              YAML\n" +
		"  E              Events of the pod\n" +
		podUsageHelp +
		ifActions(actions, podActionsHelp) +
		filterHelp +
		sortHelp +
		"\n" +
		"[accent]Description[-]\n" +
		"  ↑/↓ PgUp/PgDn  Scroll\n"
}

// eventsHelpLine is the ? help line for E on lists.
const eventsHelpLine = "  E              Events of the item (a workload's: its pods' too)\n"

const (
	eventsKeys = "" +
		"  ↑/↓       Select\n" +
		"  Enter     Open its object\n" +
		"  W         Warnings only on/off\n" +
		"  /         Filter\n" +
		"  o / O     Sort / Reverse\n" +
		"  Tab       Next panel\n" +
		"  Esc / r   Back / Refresh\n" +
		"  [accent]?         All keys[-]\n"

	eventsHelp = "" +
		"[accent]Events[-]\n" +
		"  Newest first; warnings are red. They update live.\n" +
		"  ↑/↓ j/k        Select (the whole message shows below)\n" +
		"  Enter          Open the object it's about\n" +
		"  W              Warnings only on/off\n" +
		filterHelp +
		sortHelp +
		"\n" +
		"  The cluster keeps events for about an hour (by default).\n"
)

// logsFilterHelp describes / and S on the logs screens.
const logsFilterHelp = "" +
	"  /              Show only lines containing the text (any case),\n" +
	"                 new lines too · Esc shows all again\n" +
	"  S              Save the lines shown to a file, without colours\n"

const (
	logsKeys = "" +
		"  f         Follow on/off\n" +
		"  ↑ / End   Pause / resume\n" +
		"  p         Previous instance\n" +
		"  /         Filter\n" +
		"  S         Save to file\n" +
		"  w / t     Wrap / Timestamps\n" +
		"  r / Esc   Reconnect / Back\n" +
		"  [accent]?         All keys[-]\n"

	workloadLogsKeys = "" +
		"  f         Follow on/off\n" +
		"  ↑ / End   Pause / resume\n" +
		"  /         Filter\n" +
		"  S         Save to file\n" +
		"  w / t     Wrap / Timestamps\n" +
		"  r / Esc   Reconnect / Back\n" +
		"  [accent]?         All keys[-]\n"

	workloadLogsHelp = "" +
		"[accent]Logs of all the pods[-]\n" +
		"  Lines start with their pod, e.g. [ckjwt[] for api-7cd7959ccd-ckjwt.\n" +
		"  New pods join and deleted ones are marked; up to 20 pods.\n" +
		"\n" +
		"  f              Follow new lines on/off\n" +
		"  ↑ PgUp k g     Scroll up (pauses following)\n" +
		"  End G          Jump to the end (resumes following)\n" +
		logsFilterHelp +
		"  t              Timestamps on/off\n" +
		"  w              Line wrap on/off\n" +
		"  r              Reconnect every pod (reloads their last 100 lines)\n"

	logsHelp = "" +
		"[accent]Logs[-]\n" +
		"  f              Follow new lines on/off\n" +
		"  ↑ PgUp k g     Scroll up (pauses following)\n" +
		"  End G          Jump to the end (resumes following)\n" +
		"  p              Previous container instance (kubectl logs -p)\n" +
		"  t              Timestamps on/off\n" +
		"  w              Line wrap on/off\n" +
		logsFilterHelp +
		"  r              Reconnect (reloads the last 500 lines)\n" +
		"\n" +
		"[accent]Containers (left, when the pod has several)[-]\n" +
		"  ↑/↓            Switch container (restarts the stream)\n" +
		"  Enter          Back to the logs\n" +
		"  /              Filter the containers\n"
)

const (
	dataKeys = "" +
		"  ↑/↓       Select key\n" +
		"  Enter     Reveal / hide key\n" +
		"  x         Reveal / hide all\n" +
		"  c         Copy value\n" +
		"  Esc / r   Back / Refresh\n" +
		"  [accent]?         All keys[-]\n"

	dataHelp = "" +
		"[accent]Keys (top)[-]\n" +
		"  ↑/↓            Select a key (its value shows below)\n" +
		"  Enter          Reveal or hide the selected value\n" +
		"  x              Reveal or hide all values\n" +
		"  c              Copy the selected value (works while masked)\n" +
		"  /              Filter the keys (x then acts on the keys listed)\n" +
		"\n" +
		"[accent]Value (bottom)[-]\n" +
		"  ↑/↓ PgUp/PgDn  Scroll\n" +
		"\n" +
		"  Secret values start masked; ConfigMap values start visible.\n"
)

// yamlKeys is the YAML screen's Keys box; actions adds editing.
func yamlKeys(actions bool) string {
	return "" +
		"  ↑/↓ PgUp  Scroll\n" +
		"  c         Copy YAML\n" +
		"  w         Wrap on/off\n" +
		"  x         Reveal (Secrets)\n" +
		ifActions(actions, "  e         Edit\n") +
		"  r / Esc   Reload / Back\n" +
		"  [accent]?         All keys[-]\n"
}

// yamlHelp is the YAML screen's ? help; actions adds editing.
func yamlHelp(actions bool) string {
	return "" +
		"[accent]YAML[-]\n" +
		"  ↑/↓ PgUp/PgDn  Scroll\n" +
		"  c              Copy the YAML as shown\n" +
		"  w              Line wrap on/off\n" +
		"  x              Reveal or mask Secret values\n" +
		"  r              Reload (keeps your position)\n" +
		ifActions(actions, editHelp) +
		"\n" +
		"  managedFields is hidden, as in kubectl get -o yaml.\n"
}

const (
	forwardsKeys = "" +
		"  ↑/↓       Select\n" +
		"  d         Stop / remove\n" +
		"  /         Filter\n" +
		"  Esc / q   Back / Quit\n" +
		"  [accent]?         All keys[-]\n" +
		"\n" +
		"[muted]Forwards keep running in the[-]\n" +
		"[muted]background; quitting stops them.[-]\n"

	forwardsHelp = "" +
		"[accent]Port-forwards[-]\n" +
		"  ↑/↓            Select (details below)\n" +
		"  d              Stop a running forward, or remove an ended one\n" +
		"  /              Filter the forwards\n" +
		"\n" +
		"  Start one with f on a pod or service. Forwards keep running\n" +
		"  while you navigate; quitting k8ui stops them.\n"
)
