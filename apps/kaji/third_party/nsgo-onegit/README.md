# nsgo-onegit

`gitview` of [nsgo-dev/nsgo-onegit](https://github.com/nsgo-dev/nsgo-onegit) at `ecb9c8bddd8500ae5ad536f3c70f6a0ea7575023` (MIT, see `LICENSE`), without its tests, adapted to the NSGo version Kaji uses: upstream still calls `ui` helpers that nsgo-dev/nsgo@a8c1a093a17f removed. `gitview/nsgo.go` holds their replacements. `dialogNode` in `gitview/forms.go` also follows a memo of whether its dialog is open, as a dialog whose view changed in its first frame stayed transparent. Once upstream builds against this NSGo, delete this directory and the `replace` in `apps/kaji/go.mod`.
