# Agent Note: Browser profiles keep sign-ins apart

Status: implemented

## Problem

Every page of Kaji's browser shared one set of cookies. Someone who tests a site as an administrator and as a customer, or has a private and a work account at the same service, had to sign out and in again each time.

## Decision

- **A tab belongs to a profile** (`BrowserTab.Profile`), "" for the default one, which is the store every page used so far. Nothing changes for who makes no profile.
- **The web view keeps a profile's data under the profile's ID** (NSGo's `WebView.DataStore`): cookies, local storage, IndexedDB and caches. It lies on the device the app runs on, in the web view's own folder of the app, and Kaji neither reads nor copies it. The dialog that makes a profile says so.
- **Choosing another profile loads the page of the tab again** in a new web view, as a web view takes its store only when it is made. The way back through the tab's history goes with the old one.
- **A window a page opens, and a tab opened again, keep the profile of the page.** A tab the user adds takes the profile of the one that shows. A link from a conversation and the tabs of sessions use the default one, unless they go to a tab that is there.
- **Signing out deletes only the data of that profile** and loads its pages again. The default profile can be signed out too.
- **Deleting a profile closes its tabs, then deletes its data.** The profile is marked first (`BrowserProfile.Leaving`), so that the next start ends what a crash cut off. If the data cannot be deleted, the profile is back in the menu and a notice says why: a profile that disappears with its data left behind would be worse.
- **Where the web view cannot keep profiles apart, the menu does not show**: Android, the web, and Apple systems before macOS 14 and iOS 17. NSGo refuses such a page there instead of putting it into the shared store.

## Alternatives considered

- **Take over the sign-ins of the system's browser**: reading another program's cookies asks for its key and hands every account to pages a session may drive.
- **A private window**: signs in again every time.
- **One profile for each workspace**: many workspaces are about the same account, and two accounts are often needed in one.

## Consequences

- A session can drive a tab of a profile the user opened, as it can every other tab.
- Profiles are not synced between devices.

## Verification

`browser_profiles_test.go` covers what signing out and deleting leave alone, which profile a tab, a window and a tab opened again have, and a deletion that fails or was cut off. `TestKajiBrowserProfiles` signs in to one site as two people; in a real window the site itself says who is signed in. `TestKajiBrowserProfilesPhone` uses the sheets of a phone.
