# Harness feature testing and UX feedback

**Baseline:** [Harness v0.10.0](https://github.com/mirceanton/a2a-harness/releases/tag/v0.10.0), confirmed deployed to [the home instance](https://harness.home.mirceanton.com) on Dec 15, 2026.

**Tester:** __________ · **Date:** __________ · **Build:** __________  
**Device / OS / browser:** __________ · **Browser tab or installed app:** __________ · **Account role:** __________

Tick a box once you’ve tried the check. If it failed or worked with friction, add the check ID and a note in [Feedback](#feedback). Leave blocked checks unticked and note the missing prerequisite. Use two browser profiles for account comparisons and disposable data for delete, approval and webhook tests.

For the outstanding live retests, start with **ACCESS-01** (model grants), **VOICE-02** (real-mic dictation), **NOTIFY-04** (subscribe and test Web Push) and **NOTIFY-03** (email).

## 1. First pass: loading, feedback and discoverability

Start here on desktop, then repeat the key flows on your phone. Try the slow cases once with a throttled connection if available. The feature checks below cover whether the action works; these checks cover how it feels while you do it.

- [ ] **UX-01 · First visit.** From a signed-out tab, sign in and open your first chat. Is it obvious where to start, what target is selected, and which icons mean tools, attachments, dictation and voice mode?
- [ ] **UX-02 · Opening screens.** Reload a chat and visit Inbox, Agents, Automations and Profile. Can you tell the difference between loading, an empty result, and a failure? Note each place that looks blank or stuck and for how long.
- [ ] **UX-03 · Starting a chat.** Send a first message on a slow connection. Check that the chat opens right away, your message stays visible, and you can distinguish creating the chat, sending, waiting for the first reply, streaming and completion.
- [ ] **UX-04 · While an action is pending.** Try an upload, a settings change, **Send test**, a YAML preview, and an automation test run. Is it clear that the click registered, what’s running, and when it finished? Can a second click accidentally repeat it?
- [ ] **UX-05 · Failure and recovery.** Briefly go offline while loading or sending in a disposable chat, then reconnect. Look for an error that tells you what to do next, a retry you can find, and whether your draft survived.
- [ ] **UX-06 · Finding actions.** Find how to rename a chat, start a chat with an agent, connect an account, answer an approval and test a notification. Record where you looked first, even if you eventually found the control.
- [ ] **UX-07 · Keyboard and focus.** Navigate the sidebar, composer, pickers and dialogs with Tab, Enter, arrows and Escape. Check visible focus, dismissal and focus returning to the trigger. Repeat with touch for sheets and menus.
- [ ] **UX-08 · Layout and wording.** Try a long chat title, file name, agent name and tool result on a narrow phone and a wide desktop. Flag clipped text, excessive page width, awkward scrolling, ambiguous labels and controls that look unlike the rest of the app.

## 2. Sign-in, navigation and settings

- [ ] **LOGIN-01 · Sign in.** Sign in with Keycloak from a clean browser profile. Open a bookmarked private chat while signed out and check where sign-in returns you.
- [ ] **LOGIN-02 · Stay signed in.** Reload, open a second tab and return after a break. Check that the same account and chat history are available without repeated sign-ins while the session is valid.
- [ ] **LOGIN-03 · Sign out.** Sign out and revisit a private chat or Profile URL. Check that private content is no longer visible and you can sign in again.
- [ ] **LOGIN-04 · Account isolation.** In another browser profile, use a second account. A chat, automation and Connected app belonging to the first account should not appear there; a direct private chat URL should not open.
- [ ] **NAV-01 · App shell.** Open New chat, Inbox, Automations, Agents and Profile from the sidebar or phone drawer. Check selected navigation, Back/Forward, the new-chat greeting and that you can get back to a running chat.
- [ ] **SET-01 · Appearance.** In **Profile → Settings**, change theme, accent, density, interface font and UI scale. Check the visible result and persistence after reload and on a second device signed into the same account.
- [ ] **SET-02 · Default model.** Change the default model, start a fresh chat and reload. Check that the expected model is preselected and that you can override it for one chat.

## 3. Chats, history and files

- [ ] **CHAT-01 · Model picker.** Open the target picker on desktop and phone. Look for recognizable model names, agent/team entries and icons; the internal generic agent should stay hidden.
- [ ] **CHAT-02 · Model reply.** Send a simple prompt, then a follow-up that relies on the first answer. Check streaming, formatted text/code, the final reply and retained context.
- [ ] **CHAT-03 · Retry.** On a disposable chat, interrupt the first send with a connection failure. Look for a visible failure and retry; confirm that one successful retry produces one user message and one reply.
- [ ] **CHAT-04 · Model and tools.** Pick an allowed MCP server, ask for a harmless lookup and expand the tool result. On a later turn, change the model and tool selection; check that the chat keeps its context and uses the new selections.
- [ ] **CHAT-05 · Choose an agent.** On New chat, type a leading `@` and choose an agent from the suggestions. Send the message and check the target. An established agent chat should stay with that agent, and follow-ups should not offer first-message `@` targeting.
- [ ] **CHAT-06 · Stop a turn.** Stop a running chat and check the visible status. Once it settles, try a normal follow-up.
- [ ] **CHAT-07 · Leave and return.** Close the tab during a slow turn; reopen the chat from history and verify it catches up to the saved result. Check that the chat is available on another signed-in device.
- [ ] **HIST-01 · Find a chat.** Check date groups, history filtering, the current chat highlight and the pending-approval dot when applicable.
- [ ] **HIST-02 · Automatic title.** Start a chat with a clear topic. Check the initial title, then whether it becomes a concise title without blocking the reply. Manually rename another chat just after its first message and check that a late title suggestion doesn’t overwrite your edit.
- [ ] **HIST-03 · Row actions.** Open the history row menu, rename a disposable chat and check that it persists. Try **Regenerate title** and inspect the new title or the error it reports.
- [ ] **HIST-04 · Archive and restore.** Archive a disposable chat, try **Undo**, then archive it again. Find it with the **Archived** filter and unarchive it. Reload to check the final state.
- [ ] **HIST-05 · Delete.** Delete a disposable chat. First cancel the confirmation and verify it remains; then confirm and check that it disappears and its old URL no longer opens.
- [ ] **FILE-01 · Upload.** Attach a small text file, image and PDF in a model chat. Ask a question whose answer depends on the files; check filenames, upload state and removal before sending.
- [ ] **FILE-02 · Preview and download.** Open an uploaded file from the chat and, if a test agent can return a file, an agent-generated file. Check the side panel on desktop, dialog on phone, and download for a file without a preview.
- [ ] **FILE-03 · Unsupported or expired files.** Choose a text-only agent and check how the composer explains attachment availability. With a fixture, open an expired file and check that its state is distinguishable from a slow preview.

## 4. Agents, teams and GitOps

- [ ] **AGENT-01 · Catalog.** In **Agents**, browse teams and individual agents. Check names, descriptions, icons, models, tools, team members and whether **Start chat** is easy to find.
- [ ] **AGENT-02 · Agent chat.** Start a chat from a card. Ask a permitted agent for a harmless live lookup and check whether the tool call and answer are easy to follow.
- [ ] **AGENT-03 · Coordinator.** Ask the Coordinator to delegate a read-only task, such as a TrueNAS pool-health lookup. Check that the member’s work and result are identifiable, then send a follow-up.
- [ ] **AGENT-04 · Readiness.** With examples available, compare a ready agent, a waiting or PR-open agent and a degraded agent whose gateway route is unreachable. Check that the status and the next step make sense.
- [ ] **AGENT-05 · Cluster Doctor.** If granted access, ask for a read-only cluster health summary and compare one claim with a known cluster status.
- [ ] **AGENT-06 · Streamarr.** If granted access, ask for a read-only media lookup and compare the result with the upstream app.
- [ ] **GIT-01 · New agent.** Using a disposable definition, select a model, prompt, MCP server and a subset of tools. Preview the generated YAML and check that it reflects your choices; try an invalid input and find the validation message.
- [ ] **GIT-02 · New team.** Build a disposable team with an eligible member and preview it. Check member selection and validation; a nested team should not be accepted as a member.
- [ ] **GIT-03 · Open PR.** Submit a disposable agent or team proposal and follow its PR link. Compare the changed files with the preview. For an approved test merge, follow the status through Flux; test **Start chat** once the separate gateway access grant is in place.
- [ ] **GIT-04 · Edit and remove.** As an admin, open update and deletion proposals for an app-managed disposable definition. Review the diff, changed status and GitHub link; verify a normal user cannot make those changes. Leave proposals unmerged unless the test calls for deployment.

## 5. Approvals and Inbox

Use an approval-gated test tool with no real side effects.

- [ ] **HITL-01 · Ask to approve.** Trigger a tool approval in a chat. Find it inline, in Inbox and via the history indicator. Open its details and verify you can tell what will run and with which arguments.
- [ ] **HITL-02 · Approve.** Approve as the owner. Check that the same run resumes, the tool result appears and the pending item clears from Inbox.
- [ ] **HITL-03 · Reject.** Start a fresh approval, reject it and check that the gated action does not execute. Check that chat and Inbox agree on its outcome.
- [ ] **HITL-04 · Answer a question.** Trigger an agent clarification. Answer it and check that the same run continues with the answer.
- [ ] **HITL-05 · Team approval.** Trigger a member’s approval inside a team chat. Check how the member is identified and that the decision returns to the right run.
- [ ] **HITL-06 · Ownership.** Compare an owner, a second regular user and an admin. Another regular user should not see the approval. In the admin Inbox view, check that another user’s request is redacted and can be cancelled but cannot be approved, rejected or answered on the owner’s behalf.
- [ ] **HITL-07 · Expiry.** With an expired or short-TTL fixture, check that the request is no longer actionable and that its final state is clear. The default expiry is 24 hours.
- [ ] **HITL-08 · Inbox filters.** Compare **All**, **Waiting**, **Running** and **Failed** with relevant test runs. Open a run and check that you land in the matching chat.

## 6. Automations

- [ ] **AUTO-01 · Schedule.** Create a disposable scheduled run with an agent or team, an explicit time zone and a harmless prompt. Check the schedule description, one run for the scheduled occurrence, last-run status and its Inbox chat.
- [ ] **AUTO-02 · Edit, pause and remove.** Change the schedule or prompt, pause across one scheduled occurrence, resume, then delete the test automation. Check the displayed state after each action and after reload.
- [ ] **AUTO-03 · Sample payload.** On a disposable webhook automation, run **Test with sample payload** with a known JSON value referenced in the prompt. Confirm the value in the resulting chat, then try malformed JSON and check the error.
- [ ] **AUTO-04 · Webhook delivery.** Send an authenticated test Alertmanager notification to a disposable automation and check the run and its owner. In that fixture, invalid auth should create no run; a repeated delivery with the same idempotency key should produce one run.
- [ ] **AUTO-05 · Rotate secret.** Rotate the webhook secret for the disposable automation and re-test the receiver. The previous secret should stop working and the replacement should work.
- [ ] **AUTO-06 · Approval required.** Trigger a gated operation and confirm the run waits for the automation owner in Inbox. Approve as the owner and verify the run resumes.
- [ ] **AUTO-07 · Read-only.** Ask a disposable read-only automation to use a gated tool. Check that the approval is rejected automatically, the action is skipped and no approval notification is sent. This mode applies to approval-gated actions.
- [ ] **AUTO-08 · Auto-approve.** With a harmless gated fixture, confirm the editor makes auto-approval and the owner identity clear. Run it and check that the gated step proceeds without a manual approval.
- [ ] **AUTO-09 · Context and notifications.** Enable context carryover and confirm that the next run starts a separate chat using an excerpt from the previous successful run. Enable approvals/failures-only notifications and check that a successful run doesn’t send a notice.
- [ ] **AUTO-10 · Form controls.** Use the trigger and target pickers via keyboard on desktop and touch on phone. Check that **Policy**, **Context** and **Notifications** are easy to distinguish.

## 7. Connected apps, Access, Usage and Administration

- [ ] **APP-01 · Missing connection.** Ask an agent that requires an unconnected app to do a read-only lookup. Follow the connection prompt and return to the chat; check whether the original draft and retry path are available.
- [ ] **APP-02 · Firefly.** Add a test Firefly personal access token in **Profile → Connected apps**, use **Save and test**, and ask the Firefly agent for a harmless account lookup. Compare the result with your Firefly account.
- [ ] **APP-03 · Navidrome.** Add a test OpenSubsonic API key, test the connection and ask the Navidrome agent for a harmless library or playlist lookup. Compare the result with your Navidrome account.
- [ ] **APP-04 · Replace and remove.** With a disposable upstream key, revoke it upstream and use **Test** to check the expired state. Replace it, retry the chat, then remove the connection. The saved key should never be readable back in the UI.
- [ ] **APP-05 · Separate identities.** If two upstream test accounts are available, verify Firefly or Navidrome returns each user’s own data. Try read-only lookups with available bot-backed agents (TrueNAS, MikroTik, Home Assistant or Repo Engineer) without adding personal keys for those tools.
- [ ] **APP-06 · OAuth, if configured.** Connect an OAuth-backed test app, return to Connected apps, and test and disconnect it. The reference Repo Engineer integration uses its GitHub App identity; it is not a personal OAuth test.
- [ ] **ACCESS-01 · Models.** Open **Profile → Access → Models**. Compare entries and **Granted by** labels with your actual `agentgateway` client-role grants and a live request. The raw roles banner should be absent.
- [ ] **ACCESS-02 · MCP and agents.** Check the MCP and agent/team tabs. Repeat with an account that has different roles and try an allowed and a denied target in each relevant category. Report any mismatch among Access, the picker and the request outcome; picker allowlists are configured separately.
- [ ] **USAGE-01 · Model usage.** Make a model-only chat call and check **Profile → Usage** for its requests, tokens and cost estimate if priced. Change the date range and check the daily activity after up to five minutes for its rollup.
- [ ] **USAGE-02 · Team and automation attribution.** Run a team turn and a successful automation. Check **By model**, **By agent** and the source split when populated. Member model calls should count under the team for a team turn.
- [ ] **USAGE-03 · Other clients, when enabled.** With gateway tracing configured for caller subject and client ID, make a call from an external client using the same account. Verify **By client** and **Other clients** account for it once and that the other account’s totals don’t change. On the checked home policy, the client ID attribute was absent; treat this as blocked until it is enabled.
- [ ] **USAGE-04 · Budget outcomes.** In a metered test fixture, verify a real budget denial shows **Budget reached** and a provider throttle is distinguishable. Use a compare account with `llm.unmetered` to check that it still reports usage. This does not require exhausting a live quota.
- [ ] **ADMIN-01 · User statistics.** Open **Administration** as an admin. Check user rows, chat and automation counts, last activity and 30-day usage where available. Gateway budget consumption is not part of this dashboard.
- [ ] **ADMIN-02 · Pending approvals.** Check the read-only, redacted cross-user overview in Administration. Confirm no decision actions are available there, and a regular account cannot open the dashboard.

## 8. Notifications

Use **Profile → Settings → Notifications**. Check actual delivery as well as what the app reports.

- [ ] **NOTIFY-01 · ntfy.** Enable the configured channel and use **Send test**. Confirm delivery to the intended topic and that a live approval notice opens the right chat.
- [ ] **NOTIFY-02 · Pushover.** Save your test app token and user key and use **Send test**. Verify delivery, that saved values aren’t revealed after reload, and that removing them returns the channel to the expected state.
- [ ] **NOTIFY-03 · Email.** Enable email and use **Send test**. Verify the message reaches the chosen recipient, check the displayed From address and report any failure message. Try an override recipient if you have a test mailbox.
- [ ] **NOTIFY-04 · Web Push subscribe.** Choose **Subscribe this device**, grant permission and use **Send test**. Check delivery while the app is in the background. Repeat on each device individually.
- [ ] **NOTIFY-05 · Web Push actions.** From separate live approval notifications on a supported platform, try opening the chat, **Approve** and **Reject**. Confirm the outcomes in Inbox. For a signed-out or unsupported device, check that you can get to the chat and decide there after sign-in.
- [ ] **NOTIFY-06 · Browser permission and unsubscribe.** Deny push permission in a test browser profile and check the recovery guidance. On a subscribed device, unsubscribe and verify that it stops receiving push without disabling another subscribed device.
- [ ] **NOTIFY-07 · Event routing.** Route approvals, failures and successful automation runs to different test channels and trigger one of each. Check the destination and absence of unexpected deliveries.
- [ ] **NOTIFY-08 · Quiet hours.** Set a short test window in your time zone. Verify approval and failure notices still arrive; a successful-run notification waits until quiet hours end. **Send test** bypasses routing and quiet hours.

**Known gap:** “Team or agent PR merged” and “Weekly usage summary” appear in settings but have no sender in this release. Their delivery isn’t an acceptance check.

## 9. Voice and conversation sharing

- [ ] **VOICE-01 · Voice discovery and sample.** In **Profile → Settings → Chat and voice**, check that dictation languages and Kokoro voices load without entering IDs. Choose a voice, tap **Sample**, listen, and verify your choice persists after reload.
- [ ] **VOICE-02 · Dictation with a real mic.** Grant mic access on desktop, dictate into an existing draft and stop. Check that editable text appears at the caret and no message is sent. Try a short phrase in your selected language as well as auto-detection.
- [ ] **VOICE-03 · Silence and permission.** Record silence, then try with permission denied. Check that the app distinguishes silence from denied access, stops recording, and gives you a practical next step.
- [ ] **VOICE-04 · Read aloud.** Tap read aloud on a completed reply. Check audible playback, the selected voice and the stop control.
- [ ] **VOICE-05 · Voice mode.** Start from New chat with read-aloud enabled. Speak, pause, hear the reply, then speak again. Verify it doesn’t transcribe its own playback and **Stop** ends listening. With a fixture, verify that an approval pause stops the voice loop and is visible in chat.
- [ ] **SHARE-01 · Create and view.** Share a disposable chat with tools and an attachment using the default options. Copy the link, open it signed out and then sign in as a different user. Check the read-only snapshot and default exclusions for pending approvals, detailed tool calls and attachments.
- [ ] **SHARE-02 · Snapshot and opt-ins.** Create a second link with the relevant inclusion options. Verify the selected content is visible but the viewer cannot reply or decide approvals. Add a message to the original chat and check that neither existing snapshot changes.
- [ ] **SHARE-03 · Revoke.** Revoke a link and retry the viewer URL and any shared attachment URL in the other profile. They should stop working; a separately created link should still work.

## 10. Mobile and installed app

Record phone model, OS version, browser version, and whether each result came from a browser tab or an installed app. Real devices are needed for microphone, installation, OS sharing and push.

- [ ] **PWA-01 · iPhone install and login.** In Safari, use **Add to Home Screen**, launch the standalone app, and complete Keycloak sign-in. Check the return to Harness, reopen the app and check session persistence.
- [ ] **PWA-02 · iPhone input and push.** In the installed app, retry dictation, **Sample** and voice playback. Subscribe to push, background the app and verify delivery and opening the correct chat; try approval actions if offered.
- [ ] **PWA-03 · Android install and push.** Install from Chrome, launch from the app icon, sign in and verify push delivery with the app backgrounded. Try opening the relevant chat and an approval action if offered.
- [ ] **PWA-04 · Android share target.** Share a URL or text from another app to the installed Harness app. Verify it lands in an editable New chat draft and is not sent automatically. With the app already installed, repeat while signed out to check the draft after sign-in. File sharing isn’t supported by this OS share target.
- [ ] **PWA-05 · Offline and recovery.** After a successful online visit, go offline and open a supported app screen. Check that an offline state is visible, live data isn’t presented as fresh, and reconnecting gives you a clear path to resume.
- [ ] **PWA-06 · Update.** On a version change, check the update notice with a chat open. Confirm it doesn’t force a reload over your chat, and you can load the update by closing all app windows or tabs and reopening.
- [ ] **MOB-01 · Phone layout and keyboard.** In portrait and landscape, open the drawer, target/MCP pickers, a chat and an approval. Open the keyboard and check that the composer, send button and relevant content remain reachable without horizontal scrolling.
- [ ] **MOB-02 · Tablet layout.** Rotate a tablet between portrait and landscape. Check sidebar vs. drawer, chat width, Inbox, and long forms such as Automations and Settings.

## 11. Optional operator checks

These are for a test deployment or an operator-assisted run. The [operator guide](operations.md) and [architecture index](architecture/README.md) have the setup details.

- [ ] **OPS-01 · Fresh deployment.** Have a second operator deploy a clean instance using only the guide. Record missing prerequisites or unclear steps and verify login, a model reply and an agent reply.
- [ ] **OPS-02 · Runtime branding.** Change app name, icon and custom CSS in a test deployment and verify that the browser shell and install manifest pick them up without rebuilding the frontend.
- [ ] **OPS-03 · Key rotation.** In a test deployment, rotate the session key with the old key retained. Verify an existing login and an existing authenticated automation webhook continue working.
- [ ] **OPS-04 · Worker recovery.** Run a scheduled test with two workers and verify a single run per occurrence. During a separate test, restart a worker or API process mid-run and confirm the chat can recover without a duplicate dispatch.

## Feedback

Two themes are already reported: **some waits have no clear loading indication**, and **some controls and flows are hard to discover or understand**. Please keep these in the feedback even when the underlying feature passes.

| Check ID | Result | Steps or screen | What happened | What you expected or what would help | Device / evidence |
| -------- | ------ | --------------- | ------------- | ------------------------------------ | ----------------- |
|          |        |                 |               |                                      |                   |
|          |        |                 |               |                                      |                   |
|          |        |                 |               |                                      |                   |

Use **Pass with friction**, **Fail** or **Blocked** for anything worth discussing. For a wait, include the action, roughly how long it looked idle, and what eventually appeared. For discoverability, include where you looked first and what made the correct action hard to recognize. Redact private data from screenshots and recordings.
