# Plans

Start with the [design overview](00-design.md). Keep proposals in
this directory until you implement or reject them.

Follow the examples in `liken/plans/` and `media-operator/plans/`.
Describe the problem, the contract the operator must meet, and
the alternatives you considered. Explain how to verify the design
on real hardware. See also
[milestone 56, device operators](https://github.com/liken-sh/liken/blob/main/plans/completed/56-device-operators.md).

Plan the implementation before writing code. Choose the code
structure, file layout, and names at that point. If another operator
needs to change, name it and describe the change here.

In [`completed/`](completed/), record each lab drill in the plan's
proof section.
[`open-problems/`](open-problems/) documents unresolved questions.
[`rejected/`](rejected/) records designs that were considered or tried
and set aside, along with the measurements behind those decisions.

Follow the [repository instructions](../../plans/README.md) to
number and close plans. Move a plan to `completed/` in the commit
that implements it. Date the header and record any lab results.
List pending drills in the header and close the plan without
waiting for them. If you implement part of the plan, close that
part and describe the rest in a plan or an open problem.
