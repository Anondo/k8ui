# Records a ~25s cut for posts: demo/out/k8ui-short.mp4 and .gif. Run it through demo/record.sh, after demo.tape.
Output demo/out/k8ui-short.mp4
Output demo/out/k8ui-short.gif

Set Shell "bash"
Set Theme "iTerm2 Dark Background"
Set FontSize 16
Set Width 1600
Set Height 900
Set Padding 16
Set WindowBar Colorful
Set BorderRadius 10
Set Margin 24
Set MarginFill "#2b2f3a"
Set TypingSpeed 50ms

# Start off-camera in a theme with the kubectl panel open, and a fresh HOME so no saved settings are used or changed.
Hide
Type "clear && HOME=$(mktemp -d) TMPDIR=/tmp ./k8ui --kubeconfig demo/kubeconfig --refresh 2s --theme catppuccin --show-commands"
Enter
Sleep 3s
Show

# The overview, with the kubectl behind it in the panel below.
Sleep 2.5s

# Into the shop namespace: pods with live CPU and MEM.
Tab
Type "/shop"
Sleep 500ms
Enter
Sleep 300ms
Enter
Sleep 1s
Enter
Sleep 3s

# The crash-looping pod's events, warnings in red.
Type "/payment"
Sleep 500ms
Enter
Sleep 500ms
Type "E"
Sleep 3s
Escape
Sleep 600ms

# Any resource type, CRDs included.
Type ":"
Sleep 600ms
Type "backup"
Sleep 600ms
Enter
Sleep 3s

# A theme with a live preview.
Type "T"
Sleep 1s
Down
Sleep 1s
Down
Sleep 1s
Down
Sleep 1s
Enter
Sleep 3s
