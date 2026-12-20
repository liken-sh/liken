---
title: theater-operator
---

# `theater-operator`

Press Home while the TV is showing one of its apps and the player's
picture should come back. The receiver may already have the right
input. A `Theater` tells the operator which display to show on the
TV, which receiver input to select and where to send volume changes.

The operator reads a [player](https://liken.sh/media/) and requests
actions from [equipment](https://liken.sh/equipment/) through the
Kubernetes API. You can watch the decisions it would make before
giving it control of a room.

[Install the theater operator](/docs/guides/install-the-theater-operator/)
and [declare a theater](/docs/guides/declare-a-theater/) to try it.
See the [manual](/docs/) for the handoff and the
[source](https://github.com/liken-sh/liken/tree/main/theater-operator)
for how the operator works.
