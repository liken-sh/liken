# 53, Remove legacy receiver sessions

Proposed on 2026-12-20. Nothing is built.

This is part C of [media plan 52](completed/52-independent-player-controls.md).
Wait until every room has moved and passed the reversal and playback
checks in [root plan 99](../../plans/99-theater-operator.md). Keep
the old controller and manifests available for rollback until then.

Omitting `Player.spec.control` will mean `Local`. Media will drop its
equipment watches, permissions, types, volume scales and legacy status.
Update the manuals and verify installation without the equipment
CRDs. Repeat the playback and restart drills with a provider and
with a player that uses its own sinks.
