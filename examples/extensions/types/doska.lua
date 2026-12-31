---@meta
-- The script interface of Doska extensions, API 1 (a trial one until Doska 1.0).
-- Written by `doska ext new` for the editor; it is not a part of the package.

---One change of an issue.
---@class (exact) doska.Event
---@field event string create, status, sprint.enter or sprint.leave.
---@field issue doska.Issue The issue as it will be after the change.
---@field from doska.Status The status it leaves; key and label are empty for a new issue.
---@field to doska.Status The status it moves to; the one it stays in when only the sprint changes.
---@field who string Name of the person or agent who makes the change.
---@field by "person"|"agent"|"extension" Who makes the change, as the board knows it.
---@field today string Date of the board, YYYY-MM-DD.
---@field comment string The comment that comes with the change; empty when there is none.
---@field sprint string The sprint it enters or leaves; empty at other events.
---@field why string Why it leaves a sprint: removed, moved or postponed; empty at other events.

---The issue. A text that is not set is empty; a number that is not set is nil.
---@class (exact) doska.Issue
---@field key string Like DEMO-12; empty for a new issue.
---@field type string task, bug, story, epic or subtask.
---@field title string
---@field description string
---@field project string Key of the project.
---@field priority string P0 (highest) to P3.
---@field assignee string
---@field due string Date, YYYY-MM-DD.
---@field start_date string Date, YYYY-MM-DD.
---@field sprint string Name of the sprint.
---@field fix_version string Name of the release.
---@field estimate? integer Story points.
---@field estimate_hours? number Estimate in hours.
---@field value? integer Value of the issue.
---@field fields table<string, any> Custom fields by key.
---@field checklists doska.Checklists Definition of Ready and of Done.
---@field labels string[]
---@field blockers_open integer How many issues that block this one are not closed.
---@field branches string[] Git branches linked to the issue.
---@field pulls doska.Pull[] Pull requests linked to the issue.
---@field status doska.Status The status after the change, the same as e.to.
---@field closed boolean That status is done or cancelled.
---@field parent string Key of the parent; empty when there is none or it is in another project.
---@field subtasks_open integer How many subtasks are not closed.
---@field url string Address of the issue; empty when the board does not know its own.

---A status of the workflow.
---@class (exact) doska.Status
---@field key string
---@field label string The name people see.
---@field category string backlog, active, waiting, done or cancelled.

---The checklists of an issue.
---@class (exact) doska.Checklists
---@field dor doska.Check[] Definition of Ready.
---@field dod doska.Check[] Definition of Done.

---One item of a checklist.
---@class (exact) doska.Check
---@field text string
---@field required boolean
---@field done boolean

---A pull request.
---@class (exact) doska.Pull
---@field number integer
---@field title string
---@field state "open"|"merged"|"closed"
---@field tests ""|"running"|"passed"|"failed" Result of the checks; empty when there are none.
---@field branch string Empty for a branch of a fork.

---An issue the board found. One of another project has only hidden and closed.
---@class (exact) doska.Found
---@field hidden boolean It is in another project: nothing is known but closed.
---@field key string Like DEMO-12.
---@field type string task, bug, story, epic or subtask.
---@field title string
---@field project string Key of the project.
---@field priority string P0 (highest) to P3.
---@field assignee string
---@field due string Date, YYYY-MM-DD.
---@field start_date string Date, YYYY-MM-DD.
---@field sprint string Name of the sprint.
---@field fix_version string Name of the release.
---@field estimate? integer Story points.
---@field estimate_hours? number Estimate in hours.
---@field value? integer Value of the issue.
---@field labels string[]
---@field status doska.Status Its status now.
---@field closed boolean That status is done or cancelled.
---@field parent string Key of the parent; empty when there is none or it is in another project.
---@field url string Address of the issue; empty when the board does not know its own.

---What a search gives besides its list.
---@class (exact) doska.FoundList
---@field total integer How many match, also beyond the first 50.

---One check: first when it is asked, then what it asks for. It changes nothing.
---@class (exact) doska.Validate
---@field event string|string[] create, status, sprint.enter or sprint.leave.
---@field from? string|doska.StatusIs|(string|doska.StatusIs)[] The status before: its key or its category.
---@field to? string|doska.StatusIs|(string|doska.StatusIs)[] The status after: its key or its category.
---@field why? string|string[] Why it leaves a sprint: removed, moved or postponed.
---@field type? string|string[] Type of the issue.
---@field priority? string|string[] P0 (highest) to P3.
---@field label? string|string[] The issue has the label.
---@field assignee? string|string[] Name of the assignee; @who is the one who makes the change.
---@field settings? table<string, string|number|boolean> Values that settings of the project have.
---@field need? doska.Need What must be there, all of it; if not, the answer is given.
---@field stop? boolean true: the answer is given whenever the check is asked.
---@field run? fun(e: doska.Event): doska.Answer? A function in place of need, when words are not enough.
---@field answer? string refuse (when left out), warn, or a setting that says refuse, warn or pass.
---@field say? string The text of the answer, with {places}; required with need and stop.

---A property of a status.
---@class (exact) doska.StatusIs
---@field category string|string[] backlog, active, waiting, done or cancelled.

---What an issue must have.
---@class (exact) doska.Need
---@field estimate? boolean|string|string[] points, hours; true is either.
---@field assignee? boolean|string|string[] true is anybody; @who is the one who makes the change.
---@field label? string|string[] One of the labels.
---@field checklist? string|string[] dor or dod: its required items are ticked.
---@field pull_request? boolean|string|string[] A linked pull request: open, merged, closed; true is any.
---@field tests? string|string[] Result of the tests of every open pull request; an empty text is none.
---@field subtasks? "closed" Every subtask is closed.
---@field comment? boolean true: a comment comes with the change.

---The issue. A text that is not set is empty; a number that is not set is nil. In a test every field is optional.
---@class (exact) doska.CaseIssue
---@field key? string Like DEMO-12; empty for a new issue.
---@field type? string task, bug, story, epic or subtask.
---@field title? string
---@field description? string
---@field project? string Key of the project.
---@field priority? string P0 (highest) to P3.
---@field assignee? string
---@field due? string Date, YYYY-MM-DD.
---@field start_date? string Date, YYYY-MM-DD.
---@field sprint? string Name of the sprint.
---@field fix_version? string Name of the release.
---@field estimate? integer Story points.
---@field estimate_hours? number Estimate in hours.
---@field value? integer Value of the issue.
---@field fields? table<string, any> Custom fields by key.
---@field checklists? doska.CaseChecklists Definition of Ready and of Done.
---@field labels? string[]
---@field blockers_open? integer How many issues that block this one are not closed.
---@field branches? string[] Git branches linked to the issue.
---@field pulls? doska.CasePull[] Pull requests linked to the issue.
---@field parent? string Key of the parent; empty when there is none or it is in another project.
---@field subtasks_open? integer How many subtasks are not closed.

---A status of the workflow. In a test every field is optional.
---@class (exact) doska.CaseStatus
---@field key? string
---@field label? string The name people see.
---@field category? string backlog, active, waiting, done or cancelled.

---The checklists of an issue. In a test every field is optional.
---@class (exact) doska.CaseChecklists
---@field dor? doska.CaseCheck[] Definition of Ready.
---@field dod? doska.CaseCheck[] Definition of Done.

---One item of a checklist. In a test every field is optional.
---@class (exact) doska.CaseCheck
---@field text? string
---@field required? boolean
---@field done? boolean

---A pull request. In a test every field is optional.
---@class (exact) doska.CasePull
---@field number? integer
---@field title? string
---@field state? "open"|"merged"|"closed"
---@field tests? ""|"running"|"passed"|"failed" Result of the checks; empty when there are none.
---@field branch? string Empty for a branch of a fork.

---One change to try and the answer expected.
---@class (exact) doska.Case
---@field event? string "status" when not given.
---@field rule? string Name of the only check to ask; all of them when not given.
---@field issue? doska.CaseIssue|string What differs from an empty task, or the key of an issue of the board.
---@field from string Key of the status before; "" for a new issue.
---@field to string Key of the status after.
---@field who? string "tester" when not given.
---@field by? "person"|"agent"|"extension" "person" when not given.
---@field comment? string The comment that comes with the change.
---@field sprint? string The sprint it enters or leaves.
---@field why? string Why it leaves a sprint; "removed" when not given.
---@field settings? table<string, string|number|boolean> Values of settings; the others have their defaults.
---@field want "pass"|"warn"|"refuse" The answer expected.
---@field text? string A part of the text of the warning or refusal.

---The made-up board of a test file.
---@class (exact) doska.Board
---@field project? string "DEMO" when not given.
---@field today? string Date of the board, YYYY-MM-DD; the real one when not given.
---@field statuses? doska.CaseStatus[] The statuses of the standard workflow when not given.
---@field issues? doska.BoardIssue[] What the reads of a rule find.

---An issue of the made-up board, for the reads of a rule.
---@class (exact) doska.BoardIssue
---@field key string Like DEMO-12.
---@field type? string task, bug, story, epic or subtask.
---@field title? string
---@field project? string The project of the board when not given; one of another project is hidden.
---@field priority? string P0 (highest) to P3.
---@field assignee? string
---@field due? string Date, YYYY-MM-DD.
---@field start_date? string Date, YYYY-MM-DD.
---@field sprint? string Name of the sprint.
---@field fix_version? string Name of the release.
---@field estimate? integer Story points.
---@field estimate_hours? number Estimate in hours.
---@field value? integer Value of the issue.
---@field labels? string[]
---@field status string Key of its status.
---@field parent? string Key of the parent; empty when there is none or it is in another project.
---@field blocks? string[] Keys of issues.
---@field relates_to? string[] Keys of issues.
---@field duplicates? string[] Keys of issues.

---The verdict made by doska.warn or doska.refuse.
---@class doska.Answer

doska = {}
doska.rule = {}

---The values of the settings of the manifest in the project, by key; a setting without a value is nil.
---@type table<string, string|number|boolean>
doska.settings = {}

---Asked before the status of an issue changes. Return nothing to let it pass.
---@deprecated Use doska.validate.
---@param rule fun(e: doska.Event): doska.Answer?
function doska.rule.status(rule) end

---A check before a change: it lets it pass, warns or refuses, and changes nothing.
---@param name string
---@return fun(check: doska.Validate)
function doska.validate(name) end

---The move needs a confirmation; the text is shown to the person.
---@param text string
---@return doska.Answer
function doska.warn(text) end

---The move is not made; the text is shown to the person.
---@param text string
---@return doska.Answer
function doska.refuse(text) end

---Those of the list that are equal to a value, have the fields of a table, or for which a function returns true.
---@generic T
---@param list T[]
---@param what string|number|boolean|table<string, string|number|boolean>|fun(item: T): boolean
---@return T[]
function doska.pick(list, what) end

---The date n days after the given one, before it when n is negative.
---@param date string
---@param n integer
---@param unit? "work"
---@return string
function doska.date_add(date, n, unit) end

---How many days from the first date to the second, negative when the second is earlier.
---@param from string
---@param to string
---@param unit? "work"
---@return integer
function doska.date_diff(from, to, unit) end

---An issue of the same project; nil when there is none.
---@param key string
---@return doska.Found|nil
function doska.issue(key) end

---The neighbours of an issue, the ones not closed first, at most 50.
---@param issue doska.Issue|doska.Found
---@param kind "subtasks"|"blocks"|"blocked_by"|"relates_to"|"duplicates"|"duplicated_by"
---@return doska.Found[]
function doska.related(issue, kind) end

---Issues of the same project by JQL, at most 50. Every ? stands for the next value.
---@param jql string
---@param ... string|number|boolean
---@return doska.FoundList|doska.Found[]
function doska.search(jql, ...) end

---What another file of the package returned: require "lib.text" is lib/text.lua. Every file runs once.
---@param name string
---@return any
function require(name) end

---One case of a test; only in files under tests/.
---@param name string
---@param case doska.Case
function test(name, case) end

---The made-up board of a test file; only in files under tests/, before the cases.
---@param b doska.Board
function board(b) end
