# Records docs/demo.gif. Run it through demo/record.sh, which sets up the kind cluster first.
Output docs/demo.gif

Set Shell "bash"
Set Theme "iTerm2 Dark Background"
Set FontSize 15
Set Width 1600
Set Height 900
Set Padding 16
Set WindowBar Colorful
Set BorderRadius 10
Set Margin 24
Set MarginFill "#2b2f3a"
Set TypingSpeed 60ms

# Start k8ui off-camera against the demo cluster's own kubeconfig, in a theme, with a fresh HOME so no saved settings are used or changed.
Hide
Type "clear && HOME=$(mktemp -d) TMPDIR=/tmp KUBE_EDITOR='vim -u demo/demo.vimrc -i NONE' ./k8ui --kubeconfig demo/kubeconfig --refresh 2s --theme catppuccin"
Enter
Sleep 3s
Show

# Overview: nodes and namespaces, with the description following the selection.
Sleep 2s

# H shows the kubectl behind everything k8ui does; it stays open for the rest of the demo.
Type "H"
Sleep 2s

# Filter the namespaces to "shop" with /, keep the filter with Enter, and open it: pods with live CPU and MEM.
Tab
Sleep 400ms
Type "/"
Sleep 300ms
Type "shop"
Sleep 800ms
Enter
Sleep 600ms
Enter
Sleep 3s

# The crash-looping pod: E lists its events, newest first, warnings in red.
Enter
Sleep 500ms
Type "/"
Type "payment"
Sleep 800ms
Enter
Sleep 800ms
Type "E"
Sleep 2s
Down
Sleep 2.5s
Escape
Sleep 800ms

# Deployments, filtered to the worker -> its pods -> its live logs.
Shift+Tab
Sleep 300ms
Down
Sleep 1.2s
Enter
Sleep 300ms
Type "/"
Type "worker"
Sleep 800ms
Enter
Sleep 800ms
Enter
Sleep 1.5s
Type "l"
Sleep 3.5s
Escape
Sleep 500ms
Escape
Sleep 1s

# Actions: a lists what can be done to the worker; S scales it, and typing the count confirms it.
# The list is live: READY climbs to 3/3 without a refresh.
Type "a"
Sleep 2s
Type "S"
Sleep 1.2s
Backspace
Sleep 300ms
Type "3"
Sleep 1.2s
Enter
Sleep 4s

# Edit YAML in your own editor, like kubectl edit: change LOG_LEVEL, save and quit, check the diff, y saves.
Shift+Tab
Sleep 300ms
Down@150ms 7
Sleep 1s
Enter
Sleep 1s
Type "e"
Sleep 2s
Type ":%s/LOG_LEVEL: info/LOG_LEVEL: debug/"
Sleep 600ms
Enter
Sleep 1.2s
Type ":wq"
Sleep 400ms
Enter
Sleep 3s
Type "y"
Sleep 2s

# Any resource type, CRDs included: : opens Backups, a custom resource with its own columns.
Type ":"
Sleep 800ms
Type "backup"
Sleep 800ms
Enter
Sleep 2.5s

# I hides the description panels for taller lists, and shows them again.
Type "I"
Sleep 1.5s
Type "I"
Sleep 1.2s

# Deleting asks you to type the name first; the live list drops it at once.
Down@300ms 2
Sleep 600ms
Type "d"
Sleep 1.5s
Type "users-weekly"
Sleep 800ms
Enter
Sleep 2.5s

# T picks a colour theme with a live preview: doctor-doom, dracula, then gruvbox is applied.
Type "T"
Sleep 1.2s
Down
Sleep 1.3s
Down
Sleep 1.3s
Down
Sleep 1.2s
Enter
Sleep 3.5s
