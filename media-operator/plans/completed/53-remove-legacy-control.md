# 53, Remove legacy receiver sessions

Proposed and built on 2026-12-20. The operator starts in tests
without requesting the equipment API. See the rollout and drill
results in [root plan 99](../../../plans/completed/99-theater-operator.md).

This is part C of [media plan 52](52-independent-player-controls.md).
Before removing the session API, check that each player acknowledges
its control selection and every receiver session has cleared. Keep
the B schemas and permissions until all old pods have stopped.

Omitting `Player.spec.control` will mean `Local`. Media will drop its
equipment watches, permissions, types, volume scales and legacy status.
Update the manuals and verify installation without the equipment
CRDs. Repeat the playback and restart drills with a provider and
with a player that uses its own sinks.
