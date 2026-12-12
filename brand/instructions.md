# Instructions for agents

Write for someone who knows the tools and has just opened this
repository. What would they have to learn the hard way? Put that
information where they'll see it before making the decision.

For example, an editor who finds a typo in a published skill might
reasonably fix it there. Explain where the edit belongs and why.

> To change a published skill, edit the guide in
> `docs/content/docs/guides/` and run `make -C docs skills` from the
> component directory. If you edit the published `SKILL.md` directly,
> the generator will overwrite your changes the next time it runs.

Follow the [project voice](voice.md). Agents may imitate the examples
in these files. Use examples you'd be comfortable publishing.

## Every instruction

Tell the reader what to do, when the instruction applies, and what
could go wrong if they skip it. Put exceptions next to the rule.
Reserve “always” and “never” for cases where you really mean them.

Write the rule in one place. Link to it from other files and explain
which instructions take precedence when the scopes overlap. If a
check can enforce a requirement, automate the check and tell the
reader how to run it.

When someone misses an instruction, look at what they read before
adding more text. A conflicting example can undo a perfectly clear
rule. Remove obsolete advice and put the remaining instructions in
the order a reader needs them. Avoid using capitals for emphasis.

Use examples to explain a decision. If the choice varies, show how
different circumstances lead to different choices. Make it clear
which details belong to the example and which are requirements.

## AGENTS.md

Include the decisions, constraints, and commands that apply to work
throughout the directory. Someone can list the source files in a
few seconds. Discovering why a change to a comment can invalidate
an image build takes considerably more effort.

Keep the file short. A rule that prevents a recurring mistake is
worth the space. Wait until you've seen the problem before adding
a precaution for a hypothetical mistake. Put procedures that only
some tasks require in skills and explain when to use them.

## Skills

Choose a task someone would ask for. Start the description with the
words they'd use and describe the task in the third person. Include
enough information to decide whether to load the skill without
reading the rest of it.

Put what every run needs in `SKILL.md`. Link to supporting material
from the step that needs it. Explain the project's conventions and
commands. Assume the reader already knows how to use Git, Go, and
`kubectl`.

Number the steps when order matters. Show what each step needs and
how to tell whether it worked. When several approaches are valid,
give the goal and the constraints.

## Briefs for another agent

Write a brief that makes sense without the conversation that led to
it. Explain who needs the result, what you already know, and what
you tried that didn't work. Identify the files the agent can change
and any it must leave alone. Include instructions it won't otherwise
receive.

Be explicit about actions that need approval, such as committing,
pushing, or writing to a cluster. Say what to return and how you'll
check it. Ask the agent to distinguish what it verified from what it
assumed. The [editing brief](editing-prompt.md) is an example.

## Further reading

When changing guidance for a particular model or tool, check the
current documentation. How a tool loads instructions and how much
text it reads can change between releases.

- Anthropic's [prompting guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/claude-prompting-best-practices),
  [Claude Code memory](https://code.claude.com/docs/en/memory), and
  [skill authoring guide](https://platform.claude.com/docs/en/agents-and-tools/agent-skills/best-practices)
- OpenAI's [prompting guide](https://developers.openai.com/api/docs/guides/prompt-guidance)
  and [Codex instructions](https://developers.openai.com/codex/guides/agents-md)
