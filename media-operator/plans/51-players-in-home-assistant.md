# 51, Players in Home Assistant

Proposed on 2026-12-13, as a stub.

A person using Home Assistant cannot discover a `Player`, see what
it is playing or control playback without setting up the integration
by hand. The media bus already carries status and commands.

A `Player` can sit idle between sessions. Each `Play` lasts only
until playback ends. How should Home Assistant represent the same
player across those sessions, and which controls should it offer?
