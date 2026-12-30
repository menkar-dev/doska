local function move(pulls, type)
  return { issue = { type = type, pulls = pulls }, from = "review", to = "qa" }
end

local function case(name, c, want, text)
  c.want, c.text = want, text
  test(name, c)
end

case("passed tests pass", move({ { number = 7, tests = "passed" } }), "pass")
case("failed tests are refused", move({ { number = 7, tests = "failed" } }), "refuse", "failed in pull request #7")
case("running tests are warned about", move({ { number = 8, tests = "running" } }), "warn", "still running")
case("a merged pull request does not count", move({ { state = "merged", tests = "failed" } }), "pass")
case("no pull request is warned about", move({}), "warn", "no pull request")
case("an epic needs none", move({}, "epic"), "pass")

test("other moves are not looked at", {
  from = "ready",
  to = "in_progress",
  want = "pass",
})

local running = move({ { number = 8, tests = "running" } })
running.settings = { running = "refuse" }
case("running tests may be refused", running, "refuse", "still running")

test("the status may be another one", {
  settings = { status = "review" },
  issue = { pulls = { { number = 7, tests = "failed" } } },
  from = "in_progress",
  to = "review",
  want = "refuse",
})
