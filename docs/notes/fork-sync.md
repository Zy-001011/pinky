# Fork sync (2026-11-28)

This branch of [Zy-001011/pinky](https://github.com/Zy-001011/pinky) starts at the official release **v2026.1128.2** (`8f5240654b8b79718cef55671acd3ec7bd0304b1`, `chore(release): 2026.1128.2` on [DIYgod/pinky](https://github.com/DIYgod/pinky)). Nothing was pushed to that repository, and no `v*` tag was created here.

`pinky-test-new` had merged official v2026.1111.6 and added a WebDriverAgent helper setup on the Add phone screen. Official later shipped its own Pinky-on-iPhone install. That fork commit is not in this branch: bringing it back would replace the official flow.

Official already has **Unlock without asking** (a time-bounded window for agent steps). This branch adds device runtime logs and the separate, default-off **Unlock automatically** / **Enter the saved passcode automatically** switches, and does not replace that official window.

## Version

Source stays `0.0.0-dev`, as a build from source does upstream (`docs/RELEASING.md`). A development build does not check for updates, so it does not nag against the official release.

A built artifact from this branch should be stamped **2026.1128.90** before it is built, which compares newer than v2026.1128.2:

```sh
go run ./scripts/release stamp 2026.1128.90
```

That writes the version into the checkout's `cmd/pinky/mygo.json` for that build only. It is not committed, and it is not a GitHub Release.
