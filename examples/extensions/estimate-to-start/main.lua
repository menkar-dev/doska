doska.rule.status(function(e)
  if e.to.key ~= "in_progress" or e.issue.type == "epic" then
    return
  end
  if not e.issue.estimate and not e.issue.estimate_hours then
    return doska.refuse("Estimate the issue before starting it")
  end
end)
