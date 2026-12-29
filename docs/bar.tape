# Run through "demo.sh bar", which prepares the folders used here.
Output docs/bar.gif

Set Shell bash
Set FontSize 18
Set Width 1380
Set Height 560
Set Padding 12
Set Framerate 12
Set Theme "Catppuccin Mocha"
Set TypingSpeed 60ms

# A real session. The status bar names its repo, and nothing needs you yet.
Hide
Type "cd $DEMO_PROJECT && clear && gollum --model haiku --permission-mode default --setting-sources project --strict-mcp-config --tools Read"
Enter
# The first run asks whether to trust the folder. Later ones do not, and these
# keys then do nothing.
Wait+Screen@20s /❯/
Sleep 2s
Down
Sleep 300ms
Enter
Wait+Screen@20s /file changed(.|\n)*F7 sessions/
Sleep 3s
Show
Sleep 1s
Type "what does greet.py do? one line"
Sleep 400ms
Enter
Wait+Screen@30s /done [0-9]/
Sleep 1s

# Another session stops to ask something, and the bar says so within seconds.
Hide
Alt+n
Wait+Screen@20s /other needs you/
Show
Sleep 3500ms

# F7 starts at the one that needs you.
Alt+l
Wait+Screen@10s /Recently closed/
Sleep 5s
Escape
Sleep 2s
