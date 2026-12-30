# Run through demo.sh, which prepares the folders used here.
Output docs/demo.gif

Set Shell bash
Set FontSize 16
Set Width 1200
Set Height 760
Set Padding 12
Set Framerate 12
Set Theme "Catppuccin Mocha"
Set TypingSpeed 60ms

# A real session, with its history still empty. The status bar names its repo, and nothing
# needs you yet.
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
Sleep 2500ms
Type "what does greet.py do? one line"
Sleep 400ms
Enter
Wait+Screen@30s /done [0-9]/
Sleep 2s

# Another session stops to ask something, and the bar says so within seconds.
Hide
Alt+n
Wait+Screen@20s /other needs you/
Show
Sleep 3s

# Every open session over this window, starting at the one that needs you.
Alt+l
Wait+Screen@10s /Recently closed/
Sleep 4s
Down
Sleep 2500ms
Down
Sleep 2s
Type "n"
Sleep 500ms
Type "ask Sam who gets the beta"
Sleep 700ms
Enter
Sleep 2500ms
Escape
Sleep 1500ms
