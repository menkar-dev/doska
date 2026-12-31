local work = { "task", "bug", "story", "subtask" }

doska.validate "estimate" {
  event = "status",
  to = "in_progress",
  type = work,
  settings = { hours_count = true },
  need = { estimate = { "points", "hours" } },
  say = "Estimate the issue before starting it",
}

doska.validate "story_points" {
  event = "status",
  to = "in_progress",
  type = work,
  settings = { hours_count = false },
  need = { estimate = "points" },
  say = "Estimate the issue in story points before starting it",
}
