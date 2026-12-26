# Agent Note: The Cloudflare console is a page over the window with a login of its own

Status: implemented

## Problem

Someone who deploys from Kaji leaves it for Cloudflare's dashboard to look at a zone, a Worker or a bucket. `nsgo-cloudflare` has a whole console as one view. It belongs to a Cloudflare account and not to a computer, most users have no use for it, and its API token can change a company's domains.

## Decision

`screens.CloudflareView` shows the console in one full-screen `core.Modal` beside `RemoteDesktopView`, for desktops, tablets and phones. `AppState.Cloudflare` holds its state.

- **Optional**: it is not a `NavSection`, is never restored at launch and has no place in the sidebar's list. The More menu, the tray, the command center, the settings guest of the world, the phone's settings list and Settings > Integrations offer it.
- **One fact for availability**: `AppState.Cloudflare` is nil in the js build, since Cloudflare's API answers no browser (no CORS), and every entry asks for it. The files that import the library are built with `!js` and have a stub beside them.
- **The token**: it is kept in the device's keychain through `Scope.Secrets()` and nowhere else. It never goes to a daemon, a log, an error report or persisted signals, and `CLOUDFLARE_API_TOKEN` is not read. Only an API token signs in, not the global key, which can do everything its user can. The error of a refused sign-in may hold the request with the token, so only `session.Message` of it is shown.
- **The keychain is read on the first opening**, not at launch, because reading it may ask the user. Its calls run on a goroutine one after the other (`CloudflareLogin.ask`), so a sign-out while the token is still being written ends with no token.
- **Windows**: `CloudflareLogin` is passed to other windows through `BootOptions`, as `Tailnet` is, so signing out in one signs out in all. The open page, the service and the account belong to each window.
- **Leaving**: the page closes when the user picks something it would cover: in the menu bar, the tray, the command center, a link, a notification, the desktop pet, or a share or folder from another app. Each of these goes through `Cloudflare.Leave`, also when the destination is the one already under the page. When a form of the console is not saved or a file is on its way, `Leave` asks first through the library's `console.Leaver`, and shows the destination only once the user agrees. Signing out asks the same way, and the quit guard names the page among what a quit would stop. A change of the destination or the workspace alone does not close it, because an agent's browser command and a workspace that has become ready make one too, and would discard what the user typed in the console. A dialog, the command center among them, opens over the page.

## Alternatives considered

- **A dialog like Usage, with a pushed page on phones**: it follows an existing tool. Escape in `ui.Dialog` closes the dialog from any inner page and skips the console's question about unsaved text, and the console's native split view would be nested in the phone's own page stack.
- **A destination beside the sidebar**: it would keep the workspace list in reach. The console chooses its layout by the window's width, so between 720 and 1000 points it would draw two columns in the space of one, and the destination would be there for everyone.
- **The token on the daemon**: agents and other devices could use it. It would leave the device it was typed on, which a token for a whole account should not.

## Consequences

- The app links `cloudflare-go`, which makes the first build and the binary larger.
- Whatever new entry shows a place from outside the window has to close the page as well.
- Signing out in one window takes the console of the other windows along without a question there.
- A shortcut or a menu item that acts through `runAction` changes the place under the page before the question, so who stays finds the new place there later.
- The sign-in page is the library's `console.SignIn`, so the list of the token's permissions has one home. Like the console it is in English and Simplified Chinese only.
- A phone without a paired computer shows the pairing page alone, which does not offer Cloudflare.

## Verification

`cloudflare_test.go` in `apps/kaji/internal/state` covers the keychain, both windows, changes under the open page and leaving one that holds something unsaved, against `cftest`. `TestKajiCloudflareLeaving` leaves the page from the menu bar, the command center and a link, and `TestKajiCloudflareUnsaved` does so with a form that is not saved. `TestKajiCloudflare` and `TestKajiCloudflarePhone` sign in, reopen the page and sign out on both layouts.
