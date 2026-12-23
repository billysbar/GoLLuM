# Run through demo.sh, which prepares the folders used here.
Output docs/demo.gif

Set Shell bash
Set FontSize 16
Set Width 1200
Set Height 760
Set Padding 12
Set Framerate 12
Set Theme "Catppuccin Mocha"
Set TypingSpeed 70ms

# A live session with two finished prompts.
Hide
Type "cd $DEMO_PROJECT && clear && gollum --model haiku --permission-mode default --setting-sources project --strict-mcp-config --tools Bash,Read --allowedTools 'Bash(python3:*)'"
Enter
# The first run asks whether to trust the folder. Later ones do not, and these
# keys then do nothing.
Wait+Screen@20s /❯/
Sleep 2s
Down
Sleep 300ms
Enter
Wait+Screen@20s /Nothing here yet(.|\n)*❯/
Sleep 3s
Type "run tests.py, just say how many passed"
Sleep 500ms
Enter
Wait+Screen@30s /✓ run tests/
Sleep 1s
Type "what does greet.py do? one line"
Sleep 500ms
Enter
Wait+Screen@30s /✓ what does/
Sleep 1s
Alt+h
Sleep 1s
Show

# Run the first one again.
Sleep 1500ms
Up
Sleep 1500ms
Type "r"
Sleep 1500ms
Right
Sleep 600ms
Left
Sleep 900ms
Enter
Wait+Screen@30s /✓ run tests(.|\n)*✓ what does(.|\n)*✓ run tests/
Sleep 2s

Hide
Alt+h
Sleep 500ms
Ctrl+C
Sleep 300ms
Ctrl+C
Sleep 2s
Type "export CLAUDE_CONFIG_DIR=$DEMO_WORK/agent && clear"
Enter
Sleep 500ms
Show

# Search the archive.
Type "gollum browse"
Sleep 400ms
Enter
Wait+Screen@15s /sessions \(4\)/
Sleep 1500ms
Type "/"
Sleep 400ms
Type@150ms "connection"
Sleep 1500ms
Enter
Sleep 600ms
Enter
Sleep 3500ms
