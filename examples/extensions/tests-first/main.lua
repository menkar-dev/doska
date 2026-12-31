local work = { "task", "bug", "story", "subtask" }

doska.validate "pull_request" {
  event = "status",
  to = "@settings.status",
  type = work,
  need = { pull_request = true },
  answer = "warn",
  say = "There is no pull request",
}

doska.validate "tests_failed" {
  event = "status",
  to = "@settings.status",
  type = work,
  need = { tests = { "passed", "running", "" } },
  say = "Tests failed in pull request {pull}",
}

doska.validate "tests_running" {
  event = "status",
  to = "@settings.status",
  type = work,
  need = { tests = { "passed", "failed", "" } },
  answer = "@settings.running",
  say = "Tests are still running in pull request {pull}",
}
