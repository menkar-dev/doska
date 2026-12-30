test("an issue without an estimate cannot be started", {
  from = "ready",
  to = "in_progress",
  want = "refuse",
  text = "Estimate the issue",
})

test("story points are an estimate", {
  issue = { estimate = 3 },
  from = "ready",
  to = "in_progress",
  want = "pass",
})

test("hours are an estimate", {
  issue = { estimate_hours = 1.5 },
  from = "ready",
  to = "in_progress",
  want = "pass",
})

test("zero points are an estimate", {
  issue = { estimate = 0 },
  from = "ready",
  to = "in_progress",
  want = "pass",
})

test("other moves are not looked at", {
  from = "todo",
  to = "ready",
  want = "pass",
})

test("a project may count story points only", {
  settings = { hours_count = false },
  issue = { estimate_hours = 1.5 },
  from = "ready",
  to = "in_progress",
  want = "refuse",
})
