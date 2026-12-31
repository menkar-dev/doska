---@meta
-- The script interface of Doska extensions, API 1 (a trial one until Doska 1.0).
-- Written by `doska ext new` for the editor; it is not a part of the package.

---One change of status.
---@class (exact) doska.Event
---@field issue doska.Issue The issue as it will be after the change.
---@field from doska.Status The status it leaves; key and label are empty for a new issue.
---@field to doska.Status The status it moves to.
---@field who string Name of the person or agent who makes the change.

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

---One change of status to try and the answer expected.
---@class (exact) doska.Case
---@field issue? doska.CaseIssue What differs from an empty task.
---@field from string Key of the status it leaves; "" for a new issue.
---@field to string Key of the status it moves to.
---@field who? string "tester" when not given.
---@field settings? table<string, string|number|boolean> Values of settings; the others have their defaults.
---@field want "pass"|"warn"|"refuse" The answer expected.
---@field text? string A part of the text of the warning or refusal.

---The made-up board of a test file.
---@class (exact) doska.Board
---@field project? string "DEMO" when not given.
---@field statuses? doska.CaseStatus[] The statuses of the standard workflow when not given.

---The verdict made by doska.warn or doska.refuse.
---@class doska.Answer

doska = {}
doska.rule = {}

---The values of the settings of the manifest in the project, by key; a setting without a value is nil.
---@type table<string, string|number|boolean>
doska.settings = {}

---Asked before the status of an issue changes. Return nothing to let it pass.
---@param rule fun(e: doska.Event): doska.Answer?
function doska.rule.status(rule) end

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
