# Python and Go workflow comparison

Reference [PostBot.py 6052425](https://github.com/Post-Bot-Lexi/PostBot.py/commit/60524258f638be577b093d7974156b611f3e249c). The Go runtime reads no Python files. The comparison uses an owner with empty installation settings, a synthetic bot profile and fake Telegram responses.

| Python action | Native Go check | What the comparison covers |
|---|---|---|
| Start, Settings and Cancel | TestPythonUI, TestFreshPanelCleanup | First response, ordered controls, fresh-response ordering |
| Post, Import Post and Drafts | TestPythonUI, TestImportThenLabelOnly, TestDraftLibraryPages | Empty library, imported URLs, adding a label, returning to Links |
| Edit, forwarded source, Title, Normal Title, Media, Buttons, Add Button, Change Cover, Cancel Edit and Back | TestPythonUI | Visible message text including line breaks and ordered button labels and styles |
| Edit by link or forward | TestEditLinkAndButtons, TestEditPermissionBeforeOpening, TestFreshEditDiscardsPriorTarget | Missing rights, mismatched source, target reset, original message ID |
| Edit with a new caption, button, cover or rich layout | TestCombinedEditAndCancel, TestInPlaceRichLayout, TestEditRowControls, TestEditReplacementPreviewKeepsCaption, TestEditRejectedPreservesDraft | Reuse of file IDs, entities, original labels, coordinated save, safe rejection and retry |
| Auto, Anime and Change | TestPythonUI, TestNativeTaskReports, TestNativeAnimeLinks | First setup page compared. Separate Go tests simulate configured processing and delivery |
| Copy Message and Copy Messages | TestPythonUI, TestNativeCopyChoices, TestUncertainCopyNeverReplayedForUI | Entry text, destination selection and uncertain delivery |
| Caption, Fake Buttons, Replace Media and Replace Links | TestPythonUI, TestCaptionOrder, TestFakeLayout, TestCoverBatch, TestReplaceTelegramLinks | First response compared. Separate Go checks cover transformations |
| Ongoing, Allpromo, Font Changer and Details | TestPythonUI, TestOngoing, TestFontCommand | Entry screens, font options and selected status transitions |
| Post, Auto, Anime, Change, MTProto, File Bots, Ongoing, access and nonuser message settings, Export and Add Admin | TestPythonUI, TestAccountLifecycle, TestScopedPostAccess | Blank installation screens and separate Go permission checks |
| FloodWait, recovery and cancellation | TestNativeRepeatedWait, TestNativeTaskRecovery, TestCancelNestedWait, TestAuditCancelDuringWait | Simulated waits, cancellation and restart. No real service limits triggered |

## Reproduction

Run the capture in an isolated test environment with the Python test dependencies installed. The script clears inherited environment variables before importing the reference harness. Use a disposable local MongoDB on port 27091 for Go.

```sh
python3 scripts/capture_ui.py ../PostBot.py
git diff -- internal/server/testdata/python_ui.json
LOCAL_MONGO_TEST=1 go test -count=1 -run 'TestPythonUI|TestEdit|TestCombinedEdit|TestInPlaceRichLayout' ./internal/server
LOCAL_MONGO_TEST=1 go test -race ./...
```

Review snapshot changes against the Python reference. The 40 cases compare the first visible response and 111 inline button occurrences. HTML tags are stripped for text comparison. Basic heading and body tags are checked separately on inline panels. Callback IDs, entity offsets, icons, further messages and Telegram client rendering are outside that snapshot comparison.

## Remaining differences and verification limits

The regular Go post builder retains explicit Preview and Review controls and additional album controls. Both editors offer individual row choices. Go also accepts typed row sizes. Configured settings, account setup, rich editor interactions, group permissions and the full cross-product of media and delivery options have no exhaustive paired replay. Go recovery and benchmark tests exercise local fixtures. Real Telegram bandwidth, latency, authorization and restart behavior still require a separate live run.
