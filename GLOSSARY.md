# embedded-tracker

A local issue tracker and the AI coding skills that plan, file, and implement work through it.

## Tracker

**Project**:
The set of issues belonging to a single git repository, named after that repository and identified by a short uppercase key; or an epic project.
_Avoid_: repo (when referring to the project itself), board, workspace

**Issue**:
A single unit of work in a project, carrying a title, a body, a status, and comments.
_Avoid_: ticket, task, card

**Lease**:
A time-limited claim on an issue recording an owner and expiry timestamp, acquired with `et i claim` to prevent concurrent work across harnesses. An expired lease marks the issue stale without silently changing its status.
_Avoid_: lock, reservation, assignment

**Review** (status):
The status of an issue after an agent finishes implementing it and it awaits human verification (such as a manual test, sandbox run, or deploy) before moving to done. Distinct from a dispatch reviewer's inspection of a branch.
_Avoid_: pending, waiting, blocked

**Ref**:
The identifier of an issue, formed from its project's key and sequence number, such as `ET-12`. An ADR's identifier is an ADR ref, never just a ref.
_Avoid_: issue id, ticket number

**ADR**:
An Architecture Decision Record documenting a choice that is hard to reverse, surprising without context, and the result of a real trade-off.
_Avoid_: decision log, design doc, RFC

**ADR ref**:
The identifier of an ADR stored in the tracker: its project's key, `ADR`, and sequence number, such as `ET-ADR-3`.
_Avoid_: ref (alone), ADR id, ADR number (alone)

**Epic project**:
A project whose issues are all epics, used for efforts spanning multiple projects. It belongs to no repository.
_Avoid_: epic board, roadmap

**Epic**:
An issue that groups other issues and tracks their aggregate progress: either any issue in an epic project, or an issue of kind `epic` within a normal project whose children all belong to that same project.
_Avoid_: initiative, parent issue, label

**Child**:
An issue that links to an epic.
_Avoid_: sub-issue, subtask

**Glossary mode**:
A project setting controlling whether its glossary lives in the repository or is disabled; unset until a skill checks the repository or asks the user.
_Avoid_: glossary flag, glossary location

**ADR mode**:
A project setting controlling where decision records live: in the tracker, in the repository, or disabled; unset until a skill checks the repository or asks the user.
_Avoid_: ADR flag, decision log setting

**Label**:
A free-form tag on an issue used to group related work within a project, such as a feature developed in its own worktree.
_Avoid_: tag, epic, stream

**Notes**:
Free-text guidance on a project describing the repository's own conventions for skills to read.
_Avoid_: project description (which describes what the project is, not how to work in its repo), conventions

**Agents field**:
Per-issue notes intended for agents rather than humans—recording where relevant code lives, how to verify a fix, and the commit hash where the issue was last groomed. Hidden in the web UI.
_Avoid_: context (the body's Context section is for humans), metadata

**Overview**:
The web UI view displaying issues across every project together.
_Avoid_: dashboard, board (avoided for project as well)

**Lead time**:
Elapsed time from when an issue was created until it was marked done.
_Avoid_: age (which measures how long an unfinished issue has remained open), turnaround

**Cycle time**:
Elapsed time from when an issue was first started until it was marked done.
_Avoid_: work time, duration

**Session**:
A running Claude Code or Antigravity instance (including an Antigravity subagent) as observed by the tracker through reporting hooks: its agent, state, last tool used, and active issue.
_Avoid_: agent (an agent can run multiple sessions), instance, run

## Dispatch

**Home branch**:
The branch checked out when a dispatch run begins, into which every completed implementer branch is merged.
_Avoid_: target branch, base branch

**Lane**:
The set of files an implementer is permitted to modify within a batch.
_Avoid_: area, ownership, scope (which belongs to clean-up reviews)

**Batch**:
A set of implementers executed in parallel because their lanes are disjoint.
_Avoid_: wave, round (which belongs to grilling)

**Abandoned branch**:
An implementer branch that dispatch gave up on merging, preserved so the user can merge or delete it manually.
_Avoid_: dropped branch, stale branch

**Digest**:
The excerpt of a project's notes, glossary, and ADRs relevant to a subagent's files, passed in its prompt so it does not need to read every document in full.
_Avoid_: context, summary, briefing (the brief is the subagent's instructions file)

## Planning and review

**Scope**:
The bounded portion of a codebase examined during a clean-up review.
_Avoid_: target, range (a git range is one way to specify a scope)

**Frontier**:
During grilling, the set of open decisions whose prerequisites have already been settled.
_Avoid_: next questions, open questions
