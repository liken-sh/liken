# 102, Keep HDMI active when Back returns to the browser

Proposed and built on 2026-12-21. The hardware drill has not run.

On two exits from playback the browser kept its region on the display.
The playback surface lost its region before Theater could replace the
claim on the TV. Equipment saw the old claim alone and sent Inactive
Source. The TV switched to its tuner about two seconds later.

[Theater](../../theater-operator/plans/00-design.md) will name both
claims in the same source report while both have a region on the
same display. The primary claim stays in `claim`. An optional
`alternateClaim` names the other picture. Theater will clear it
when only one remains.

[Equipment](../../equipment-operator/plans/00-design.md) will accept
either claim with a region on that display while the source is ready
and has a primary claim. A different client's surface cannot keep
the input active. A delay would leave a blank input active on real
picture loss and still depend on how fast the watches catch up.

Install Equipment first so the API server accepts the extra field.
Exercise the display update before the TV update, then remove both
pictures and check the CEC messages. On a TV, start playback, press
Back and check that the browser stays on HDMI. Wake policy stays
the same as in [root plan 99](99-theater-operator.md).
