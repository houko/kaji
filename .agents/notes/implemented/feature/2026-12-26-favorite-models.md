# Agent Note: Favorite models stand above the list, across providers

Status: implemented

## Problem

The model menu lists only the models of the provider in use. A model of another one took two trips through the menu, or a search in the model browser, each time.

## Decision

- **A star in the model browser marks a model**, on the desktop and on the phone. The marked ones come first there, in the order they were marked, and answer the search like the others.
- **The composer's model menu and Home's show them above the models of the provider in use**, with the mark of their provider. Nothing shows while no model is marked.
- **Choosing one takes its provider along** (`AppState.SelectModel`), with the mode and thinking level last used there, or its defaults. It is one change of the session. The browser goes the same way now: it used to keep the mode and thinking level of the provider before, which the new one may not have.
- **The marks belong to the device** (`kaji.favoriteModels`), under the names of provider and model. A host that has no such model, or whose provider is off, does not show it, and the mark stays for the other hosts.

## Alternatives considered

- **The models used last**: needs no mark. The list then moves with every try, and what stands where cannot be learned.
- **Keep the marks on the host**: every device would show the same. A favorite is a habit of a person, and a host can have several people.

## Consequences

- A marked model stands twice in a list that also holds its provider's models.
- A phone and a computer of the same person have their own marks.

## Verification

`TestFavoriteModels` covers the order, hidden providers and what the session is asked for, `TestKajiFavoriteModels` the browser, the menu and Home, and the phone's browser is part of the search test in `internal/ui/modals`.
