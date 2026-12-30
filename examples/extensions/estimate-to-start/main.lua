doska.rule.status(function(e)
  if e.to.key ~= "in_progress" or e.issue.type == "epic" then
    return
  end
  local hours = doska.settings.hours_count and e.issue.estimate_hours
  if not e.issue.estimate and not hours then
    return doska.refuse("Estimate the issue before starting it")
  end
end)
