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

# Open the "shop" namespace (default, kube-node-lease, kube-public, kube-system, local-path-storage, shop).
Tab
Sleep 500ms
Down@250ms 5
Sleep 1s
Enter
Sleep 3s

# Deployments -> the worker's pods -> its live logs.
Down
Sleep 1.5s
Enter
Down@400ms 2
Sleep 1s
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
