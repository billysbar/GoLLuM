# Run through "demo.sh copilot", which prepares the folders used here.
Output docs/copilot.gif

Set Shell bash
Set FontSize 18
Set Width 1380
Set Height 700
Set Padding 12
Set Framerate 12
Set Theme "Catppuccin Mocha"
Set TypingSpeed 60ms

# A real Copilot session, with the same status bar.
Hide
Type "cd $DEMO_PROJECT && clear && gollum copilot --no-custom-instructions --disable-builtin-mcps --no-auto-update --sync-session=off"
Enter
Wait+Screen@20s /commands(.|\n)*other needs you(.|\n)*F7 sessions/
Sleep 3s
# Copilot begins with news and offers, which soon go out of date.
Type "/clear"
Sleep 1s
Enter
Wait+Screen@20s /fresh session/
Sleep 3s
Show
Sleep 1s
Type "what does greet.py do? one line"
Sleep 400ms
Enter
Wait+Screen@40s /Hello/
Sleep 4s

# Both agents' sessions in one list.
Alt+l
Wait+Screen@10s /Recently closed/
Sleep 3s
Down
Sleep 700ms
Down
Sleep 3s
Escape
Sleep 1500ms

# The history of this one.
Alt+h
Sleep 4s
Alt+h
Sleep 1500ms
