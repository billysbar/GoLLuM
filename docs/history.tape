# Run through "demo.sh history", which prepares the folders used here.
Output docs/history.gif

Set Shell bash
Set FontSize 16
Set Width 1380
Set Height 860
Set Padding 12
Set Framerate 12
Set Theme "Catppuccin Mocha"
Set TypingSpeed 60ms

# A made-up conversation, resumed in the real Claude Code.
Hide
Type "cd $DEMO_PROJECT && clear && gollum --resume=$DEMO_SESSION --model haiku --permission-mode default --setting-sources project --strict-mcp-config --tools Read"
Enter
Wait+Screen@20s /❯/
Sleep 2s
Down
Sleep 300ms
Enter
Wait+Screen@20s /files changed(.|\n)*F7 sessions/
Sleep 3s
Show
Sleep 1500ms

# The history is at the last prompt. Move into it and go up through the others.
Alt+h
Sleep 2500ms
Up
Sleep 1800ms
Up
Sleep 1800ms
Up
Sleep 2200ms
Up
Sleep 2500ms

# Open its steps, which show the diffs, then the output of the last command.
Tab
Sleep 800ms
Enter
Sleep 3500ms
Tab
Sleep 600ms
Tab
Sleep 1500ms
Tab
Sleep 600ms
Enter
Sleep 3s

# Find a prompt by a word in it or in its reply.
Left
Sleep 500ms
Type "/"
Sleep 400ms
Type "Retry-After"
Sleep 2500ms
Enter
Sleep 1500ms
Escape
Sleep 1s

# Back to the agent, which gets the whole window.
Alt+h
Sleep 1500ms
