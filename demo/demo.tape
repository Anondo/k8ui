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
Type "clear && ./k8ui --kubeconfig demo/kubeconfig --refresh 2s"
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

# Secrets: values stay masked until revealed.
Shift+Tab
Down@150ms 8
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
