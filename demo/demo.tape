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

# Start k8ui off-camera against the demo cluster's own kubeconfig.
Hide
Type "clear && TMPDIR=/tmp KUBE_EDITOR='vim -u demo/demo.vimrc -i NONE' ./k8ui --kubeconfig demo/kubeconfig --refresh 2s"
Enter
Sleep 3s
Show

# Overview: nodes and namespaces, with the description following the selection.
Sleep 2.5s

# Filter the namespaces to "shop" with /, keep the filter with Enter, and open it.
Tab
Sleep 500ms
Type "/"
Sleep 400ms
Type "shop"
Sleep 1s
Enter
Sleep 800ms
Enter
Sleep 2.5s

# Into the pods; o cycles the sort column: NAME, READY, STATUS, then RESTARTS (most first),
# which brings the crash-looping pod to the top.
Enter
Sleep 1s
Type "o"
Sleep 700ms
Type "o"
Sleep 700ms
Type "o"
Sleep 700ms
Type "o"
Sleep 2.5s

# Deployments, filtered to the worker -> its pods -> its live logs.
Shift+Tab
Sleep 300ms
Down
Sleep 1.5s
Enter
Sleep 300ms
Type "/"
Type "worker"
Sleep 800ms
Enter
Sleep 800ms
Enter
Sleep 2s
Type "l"
Sleep 5s
Escape
Sleep 500ms
Escape
Sleep 1s

# Actions: a lists what can be done to the worker; S scales it, and typing the count confirms it.
# The list is live: READY climbs to 3/3 without a refresh.
Type "a"
Sleep 2.5s
Type "S"
Sleep 1.2s
Backspace
Sleep 300ms
Type "3"
Sleep 1.5s
Enter
Sleep 5s

# Edit YAML in your own editor, like kubectl edit: change LOG_LEVEL, save and quit, check the diff, y saves.
Shift+Tab
Sleep 300ms
Down@150ms 7
Sleep 1s
Enter
Sleep 1s
Type "e"
Sleep 2.5s
Type ":%s/LOG_LEVEL: info/LOG_LEVEL: debug/"
Sleep 700ms
Enter
Sleep 1.5s
Type ":wq"
Sleep 500ms
Enter
Sleep 3s
Type "y"
Sleep 2.5s

# Secrets: values stay masked until revealed.
Shift+Tab
Down
Sleep 1s
Enter
Sleep 500ms
Type "x"
Sleep 2s
Enter
Sleep 2.5s
Escape
Sleep 1s

# Every screen lists its keys with ?.
Type "?"
Sleep 3s
Escape
Sleep 1s
Escape
Sleep 1.5s
