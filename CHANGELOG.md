# Changelog

## [Unreleased]

### Changed

- Phone number matching and validation use libphonenumber metadata 9.0.46

## [0.4.4] - 2026-12-25

### Fixed

- The Beeper bridge handles message statuses in order when Messages reports delivery immediately after a message is bridged, through the update to mautrix 0.34.0.
- A typing indicator or send that imsg gives up waiting on no longer blocks every later message. imsg refuses all further changes until its child restarts, so imsgbus now stops it and restarts. A message imsg refused this way fails at once instead of showing as possibly sent.

## [0.4.3] - 2026-12-15

### Changed

- Beeper shows a contact by the one address that stands for them, their phone number when they have one, instead of whichever of their email addresses sorted last.

## [0.4.2] - 2026-12-15

### Fixed

- The first message of a chat started from Beeper by SMS or RCS no longer shows twice in Beeper.

## [0.4.1] - 2026-12-15

### Added

- A chat started from Beeper or the MCP server with someone not on iMessage starts by SMS, or RCS when the recipient has it, the way Messages does. Its first message is a text, not a file. imsg sends it by scripting Messages, so imsgbus now carries the Apple Events entitlement, and macOS asks once whether imsgbus may control Messages. macOS asks this of the process that launched imsgbus when a wrapper such as a mise shim starts it, so start imsgbus's own binary.

## [0.4.0] - 2026-12-14

### Added

- Beeper can start a chat with a phone number or email address that has none yet. Its room opens at once, and its first message starts an iMessage chat in Messages once Apple confirms the address is on iMessage. An address that isn't fails that first message with a note to text it from the phone first.

### Changed

- imsgbus needs imsg 0.22.0 or later. It tells a change to a group from a message by the kind of row imsg now reports, instead of by its having neither text nor files.
- The MCP server's `send_message` starts a new chat the same way. It had failed for anyone imsg hadn't seen before.

### Fixed

- MCP tools accept whole numbers written as `3.0` or `1e2` for integer arguments such as `limit` and `index` again.

## [0.3.1] - 2026-12-09

### Fixed

- A message Messages marks failed and then sends after all shows as sent in Beeper again. Messages gives up on an SMS or RCS message when the iPhone doesn't confirm its relay within three minutes, and clears the failure when the confirmation comes late, but Beeper kept showing it as not delivered.
- Phone numbers written with decimal digits such as Bengali digits now match the same contacts as numbers written with ASCII digits.

## [0.3.0] - 2026-11-27

### Added

- The Beeper bridge and the MCP server can each be turned off: `network.mcp.enabled: false` runs the bridge with no MCP listener, and `network.matrix.enabled: false` serves MCP alone, without connecting to Matrix or needing a registered bridge. Both are on by default, so an existing config keeps serving both.

## [0.2.20] - 2026-11-22

### Fixed

- A send from Beeper that Messages fails at once shows as failed too. The failure could reach the bridge before Messages' copy of the message did, when there was nothing yet to mark, and the copy then marked it sent.

## [0.2.19] - 2026-11-22

### Fixed

- A message Messages couldn't send, such as an SMS or RCS message while the iPhone doesn't forward texts to the Mac, shows as failed in Beeper. Messages takes the message before it sends it, so Beeper had marked it sent.

## [0.2.18] - 2026-11-20

### Removed

- The one-time edit of group changes backfilled as unsupported, which ran once under 0.2.17. bridgev2 doesn't count edits from the network, so it would have sent them again on every start.

## [0.2.17] - 2026-11-20

### Fixed

- Group changes backfilled before 0.2.3, which Beeper still showed as "Unsupported message", are edited once into the description the bridge sends for them now, such as "left the conversation".

## [0.2.16] - 2026-11-19

### Fixed

- Reading a chat in Beeper marks it read in Messages whatever event Beeper puts the read receipt on. A receipt on a room update, as after the first message from a new sender, was ignored and left the chat unread in Messages and on every other Apple device.

## [0.2.15] - 2026-11-16

### Fixed

- A 👍, 👎 or ❓ tapback from Beeper stays the reaction Beeper sent, rather than being removed and sent again when Messages records it: tapbacks both ways now carry Matrix's emoji variation selectors, which Messages leaves off.

## [0.2.14] - 2026-11-14

### Changed

- A text sent from Beeper shows as sent once Messages records it, and takes the GUID Messages recorded it under. When imsg can't confirm a send but Messages may have made it anyway (imsg's `retry_safe: false`), the text waits for Messages' row instead of failing in Beeper, where trying it again would send it twice; if Messages hasn't recorded it after a minute, Beeper says it may not have been sent. This readies the bridge for imsg's stricter `send.tracked` (openclaw/imsg#385).

## [0.2.13] - 2026-11-08

### Changed

- The address that stands for someone in Contacts is the phone number their card marks primary, rather than their least phone number, so their ghost carries the number Contacts shows first, and changing the primary number in Contacts changes it.

## [0.2.12] - 2026-11-08

### Changed

- Someone in Contacts is one person in Beeper, as on every other network, however many of their addresses they write from: one ghost, named for them and listing all their addresses, in their own room and in every group. Beeper counts a room's people to tell a one-on-one chat from a group, so a contact with a number and an email no longer shows as a group, and a group no longer lists someone once per address. Their earlier messages and tapbacks move to that ghost, so a tapback they change later still replaces the one they gave from another address.

## [0.2.11] - 2026-11-06

### Fixed

- Trying a failed send from Beeper again in Messages no longer brings a second copy of the message into Beeper: Messages resends it under the same GUID in uppercase, and the bridge now takes that as the message Beeper already shows.

## [0.2.10] - 2026-11-06

### Fixed

- A resync of every chat, as after rooms merge, no longer fails dozens of chats with imsg's "Server busy": requests beyond 64 at once wait their turn instead of passing imsg's limit of 128 outstanding.

## [0.2.9] - 2026-11-06

### Changed

- Someone in Contacts has one room in Beeper, and one conversation in the MCP tools, however many of their addresses they've written from, as Messages shows them: two phone numbers, or a number and an email, used to bring a room each. Sends go to their newest chat Messages' filter left alone, or to the address an MCP caller names. Rooms follow Contacts, on connect and whenever Contacts changes: of the rooms that now share a conversation, the one with the most messages stays and takes in the others' history from before its oldest message and after its newest, and the rest are deleted; messages from them in between stay in Messages only.

## [0.2.8] - 2026-11-06

### Changed

- The MCP tools see a person's filtered chats as one conversation, as Beeper does. `list_chats` lists each conversation once, with its unread messages from all of its chats, and says when Messages' filter has it under promotions, transactions or unknown senders. `mark_read` marks every chat of the conversation read, `search_messages` with a `chat` searches all of them, and `send_message` sends to the chat the filter left alone.

### Fixed

- Searching for messages from someone whose chat Messages' filter sorted finds them. The index stored those senders with the filter's category read as phone-number letters, as in `+1202555017676738`, so no address or name matched; the index needs rebuilding to fix the messages already in it.

## [0.2.7] - 2026-11-06

### Changed

- A person has one room in Beeper, however many chats Messages' filter splits them across. Messages files a message from someone not in Contacts under a chat of its own for each category (Transactions, Promotions, Unknown Senders), so one number used to bring a room per category. Their messages now share one room, which is low priority while the newest one is filtered, and moves out of it when one arrives in the conversation list, as after Mark as Known. Sends go to the chat Messages left alone; reading, tapbacks, edits and deletes reach whichever chat holds the message. On connect, rooms split this way are deleted and come back as one with their combined history.

## [0.2.6] - 2026-11-06

### Changed

- Deleting a chat in Beeper moves it to Recently Deleted in Messages instead of erasing it, so it can be recovered there, which brings it back into Beeper. This needs imsg 0.21.0 (openclaw/imsg#381).

## [0.2.5] - 2026-11-05

### Fixed

- Reading a chat in Beeper whose newest event is a tapback marks it read in Messages. Beeper puts the read receipt on the tapback, which imsgbus used to ignore, so the chat stayed unread until the next message.

## [0.2.4] - 2026-11-05

### Fixed

- A message sent from Beeper no longer comes back as a second copy when Messages saves it under a GUID other than the one imsgbus sent it with (openclaw/imsg#385). imsgbus matches Messages' copy to the send by chat and text, and points the message Beeper shows at Messages' GUID, so receipts and tapbacks on it still arrive.

## [0.2.3] - 2026-11-05

### Fixed

- A change to a group, such as someone being added, removed or leaving, or a new name or photo, comes into Beeper as a line from whoever made it ("Dana added Sam to the conversation") instead of "Unsupported message". imsg doesn't report what these rows are, so imsgbus reads them from chat.db. Messages already in Beeper keep the old placeholder.

## [0.2.2] - 2026-11-03

### Changed

- Every chat with a message comes into Beeper on connect, with its full history, not only those active in the last 30 days.

## [0.2.1] - 2026-11-03

### Fixed

- Backfilling older history no longer stops at a chat's oldest bridged message: imsg returned that message again as older than itself, and Beeper's bridge failed the page.

## [0.2.0] - 2026-11-03

### Added

- Deleting a chat syncs both ways. A chat deleted in iMessage leaves Beeper, including one deleted while imsgbus was down, and comes back when it is recovered from Recently Deleted or gets a new message; a delete on another device arrives once the Mac syncs Messages in iCloud. Deleting a chat in Beeper erases it from Messages on the Mac, without Recently Deleted, and leaves it on your other devices.
- Log events name the chat and message they are about, and `mcp_tool` logs a call's arguments without the text of messages sent.

## [0.1.1] - 2026-11-03

### Fixed

- Contacts reloads only when Contacts changes, not every 2 seconds: reading the address book set off the next reload, and each reload reapplied Contacts to every person in Beeper.

## [0.1.0] - 2026-11-03

### Added

- A Beeper bridge for the Apple Account that Messages on the Mac is signed in to, for one-on-one and group chats:
  - Messages both ways, with replies, attachments and voice messages; a file's caption goes as a message of its own, as in Messages.
  - Tapbacks both ways, including emoji tapbacks; one per person per message, as in iMessage.
  - Edits and unsends both ways, within Apple's 15- and 2-minute windows.
  - Read receipts both ways: reading in Beeper marks the chat read on iMessage once nothing newer from the other side is unread, and reads on your other devices or by the other person show in Beeper. Delivery receipts too.
  - Typing indicators both ways in one-on-one chats.
  - Chats active in the last 30 days appear in Beeper on login, with their recent history.
  - People show as Contacts names them, with their contact photo, and follow edits in Contacts; anyone else shows as their number written out.
  - Chats that Messages filters into Transactions, Promotions or Unknown Senders go to Beeper's Low Priority.
  - Stickers arrive as stickers.
- An MCP server for agents, over Streamable HTTP behind a bearer token, that speaks in contact names: people and chats go in and come out by name, a phone number or email only when asked for, and an ambiguous name is an error listing who it could be. Its tools list chats or an unread digest, read a chat's history, search every message, show an image attachment, send, tapback, edit, unsend and mark read.
- Log events for traffic, latency, failures and anything bridged as unsupported, with a heartbeat every 5 minutes; see the README.
