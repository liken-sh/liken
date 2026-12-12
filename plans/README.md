# The plans

Use this directory for work that spans components. For changes to
a single component, use its own `plans/` directory. For example,
[`liken/plans/`](../liken/plans/) contains the plans for the OS,
including the [design overview](../liken/plans/00-design.md).

Explain the problem, the design you chose, and the reasons for each
decision. Describe how you'll test the design. When you run a test
in the lab, record what you measured.

Each `plans/` directory has its own numbering. To number a new plan,
find the highest plan number in that directory and its subdirectories
and add one. Keep existing numbers.

Leave proposals at the top of the directory. Move a plan to
`completed/` in the commit that implements it. In the header, give
the date, the results of any lab drills, and a list of drills you
still need to run. A pending drill doesn't keep the plan open or
require a separate document.

If you implement part of a plan, close that part. Move the remaining
work to a plan that covers it or write a new one. If you're still
working out what to do, describe the open problem.

Use `open-problems/` for unresolved bugs and design questions.
Describe the evidence, possible fixes, and any decisions you need
to make. Leave these documents unnumbered until the scope is clear.

Keep rejected designs in `rejected/`, including designs you tried
and later removed. Explain why you set each one aside so the next
person can see what you considered.

See the [plans skill](../.agents/skills/plans/SKILL.md) for the full
procedure.
