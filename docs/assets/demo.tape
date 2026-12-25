# VHS tape — render with: vhs docs/assets/demo.tape
# Requires: https://github.com/charmbracelet/vhs
Output docs/assets/tui-demo.gif
Set FontSize 14
Set Width 1100
Set Height 640
Set Theme "Catppuccin Mocha"
Set TypingSpeed 45ms
Set PlaybackSpeed 1.0

Hide
Type "clear"
Enter
Show

Type "./harnix run --mock --no-tui \"Summarize this repository\""
Enter
Sleep 2s

Type "./harnix trace latest"
Enter
Sleep 1.5s

Type "./harnix replay latest"
Enter
Sleep 1.2s

Type "./harnix diff prev latest"
Enter
Sleep 1.2s

Type "./harnix stats"
Enter
Sleep 2s
