doska.rule.status(function(e)
  if e.to.key ~= doska.settings.status or e.issue.type == "epic" then
    return
  end
  if #e.issue.pulls == 0 then
    return doska.warn("There is no pull request")
  end
  for _, p in ipairs(e.issue.pulls) do
    if p.state == "open" and p.tests == "failed" then
      return doska.refuse("Tests failed in pull request #" .. p.number)
    end
    if p.state == "open" and p.tests == "running" and doska.settings.running ~= "pass" then
      local answer = doska.settings.running == "refuse" and doska.refuse or doska.warn
      return answer("Tests are still running in pull request #" .. p.number)
    end
  end
end)
