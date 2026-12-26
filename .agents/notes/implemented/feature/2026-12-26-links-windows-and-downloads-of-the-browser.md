# Agent Note: Links, new windows and downloads of the browser

Status: implemented

## Problem

A session that runs on another computer prints `http://localhost:5173`, and a press on it opened the browser of the computer in front of the user, where nothing or another server answers. Inside Kaji's browser, a link for a new window did nothing, and neither did a link that gives a file.

## Decision

- **A link opens where its page is** (`AppState.OpenWebLink`). A loopback address of a computer the app is connected to opens in Kaji's browser, which reaches it through the tunnel of `browser_forward.go`. Every other link opens in the system's browser as before, also a loopback address of this computer. This holds for replies, documents, visual cards and terminals.
- **The menu of a link offers the other browser** (`webLinkMenu`), the one a press uses first.
- **A link never takes a page away** (`OpenInBrowserTab`). It goes to the tab that shows its page already, to a blank one, or to a new one, and never to a tab of a session.
- **A new window becomes a tab beside its page** (`BrowserState.OpenWindow`). The web view says whether the user caused it. If not, a notice offers to open it, so that a page cannot fill the browser with tabs. Only web pages get a tab.
- **A file goes to the user's downloads folder**, under a name that no file there has. It shows under the page and in a notice with a button for the file manager. Nothing opens it. Control and format characters go from the name, as a right-to-left override can make a program look like a picture, and on Windows also what names a device or a stream there. Phones have no such folder, so there the file stays with the app until the user saves it, and goes with its entry in the list.
- **A downloaded file carries the system's mark**, so that Gatekeeper and SmartScreen check a program before it first runs. WebKit sets `com.apple.quarantine` itself, also for an app that does not ask for it in its `Info.plist`; the window scenario reads it (`0083;…;com.apple.WebKit.Networking`). Edge writes the `Zone.Identifier` stream for its own downloads; whether WebView2 does so inside another app could not be tried here, so `markDownloaded` adds the stream where it is missing once the file has its final name.
- **A tab gives five files, then the user is asked** (`letsDownload`). The web view does not say whether the user caused a download, so one page could fill the disk. Android's web view asks nobody before it saves a file, so this does not hold there.
- **The address stays what the person typed** (`addressBar`). Every step of a loading page wrote its own address over the field, also in the middle of typing. A typed address now stays until it is sent; Escape, leaving the bar or another tab goes back to the address of the page. The field and "Go" count as one bar, with the focus or the mouse on it, because Windows and Linux take the focus off a field before the press beside it is heard.
- **The browser stays while a file arrives** (`browserSwitch`). Its web views normally go when another pane shows, and a download ends with its web view.

## Alternatives considered

- **Every link in Kaji's browser**: it has none of the sign-ins of the system's browser, and it is not what people are used to.
- **Ask where to save each file**: WebKitGTK wants the answer at once, and browsers use the folder too.
- **Limit the downloads that run at once**: a page could still give one small file after the other.
- **A library for file names**: those found neither drop format characters nor keep a file's ending when they shorten it.
- **Download outside the web view**: it would survive the page, but not carry its cookies, forms or `blob:` addresses.

## Consequences

- A download still ends when its tab closes, the app switches computers or the mobile view is toggled. The list and a notice say so.
- The list is not kept over a restart. The files in the downloads folder are.

## Verification

`web_links_test.go` covers which browser a link opens in, the tab it gets, windows with and without a press, file names, and downloads that end early or on a phone. `TestKajiBrowserLinks` follows links of another computer's session; in a real window it also presses the links of a running page and leaves the browser while a file arrives. `TestThePageLeavesATypedAddressAlone` has pages load under a typed address on a desktop and a phone.
