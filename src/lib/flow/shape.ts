// The table Every field: a copy of server/internal/flow/shape.json, which the
// web image's build does not see. copies.test.ts holds the two equal, byte for
// byte.
export const SHAPE_JSON = String.raw`{
  "flow": [
    ["flow", "scalar", "int:1:1", "", "*"],
    ["title", "scalar", "text:40", "", "*"],
    ["titles", "map", "texts:40", "", ""],
    ["fills", "scalar", "bool", "", ""],
    ["campaign", "scalar", "bool", "", ""],
    ["runs", "object:runs", "", "", ""],
    ["parameters", "list:parameter:name:key", "", "", ""],
    ["starts", "list:start:id:id", "", "", "*"],
    ["steps", "list:step:id:id", "", "", "*"],
    ["layout", "layout", "", "", ""]
  ],
  "runs": [
    ["at-once", "scalar", "int:1:10", "", "*"]
  ],
  "parameter": [
    ["name", "scalar", "", "", "*"],
    ["label", "scalar", "text:60", "", "*"],
    ["labels", "map", "texts:60", "", ""],
    ["type", "scalar", "word:int|percent|duration|time|bool|choice|text", "", "*"],
    ["default", "scalar", "setting", "", "*"],
    ["least", "scalar", "setting", "", ""],
    ["most", "scalar", "setting", "", ""],
    ["values", "scalars", "text:60", "", ""]
  ],
  "take": [
    ["name", "scalar", "", "", "*"],
    ["label", "scalar", "text:60", "", "*"],
    ["labels", "map", "texts:60", "", ""],
    ["type", "scalar", "word:int|percent|duration|time|bool|choice|text", "", "*"],
    ["default", "scalar", "setting", "", ""],
    ["least", "scalar", "setting", "", ""],
    ["most", "scalar", "setting", "", ""],
    ["values", "scalars", "text:60", "", ""]
  ],
  "start": [
    ["id", "scalar", "", "", "*"],
    ["kind", "scalar", "word:hand|schedule|fact|measured|point|flow|failed", "", "*"],
    ["title", "scalar", "text:60", "", ""],
    ["cron", "scalar", "schedule", "schedule", "schedule"],
    ["fact", "scalar", "fact", "fact", "fact"],
    ["where", "map", "fixed", "fact", ""],
    ["point", "scalar", "fact", "point", "point"],
    ["of", "scalars", "automation", "failed", ""],
    ["takes", "list:take:name:key", "", "hand flow", ""],
    ["next", "scalar", "step", "", "*"]
  ],
  "step": [
    ["id", "scalar", "", "", "*"],
    ["kind", "scalar", "word:action|choose|each|parallel|wait|ask|tell|script|flow|model|answer|end", "", "*"],
    ["title", "scalar", "text:60", "", ""],
    ["command", "scalar", "command", "action", "action"],
    ["flow", "scalar", "automation", "flow", "flow"],
    ["with", "map", "values", "action flow", ""],
    ["until-done", "scalar", "bool", "action", ""],
    ["value", "scalar", "value", "choose", "choose"],
    ["cases", "list:case:name:", "", "choose", "choose"],
    ["in", "scalar", "value", "each", "each"],
    ["at-once", "scalar", "int:1:20+", "each", ""],
    ["most", "scalar", "int:1:10000+", "each", ""],
    ["on-failure", "scalar", "word:go-on|stop", "each", ""],
    ["gives", "scalar", "value", "each", ""],
    ["for", "scalar", "duration+", "wait", ""],
    ["until", "scalar", "time+", "wait", ""],
    ["fact", "scalar", "fact", "wait", ""],
    ["where", "map", "values", "wait", ""],
    ["show", "map:20", "values", "ask tell", "ask tell"],
    ["calls", "scalars", "command", "script", ""],
    ["code", "scalar", "long:65536", "script", "script"],
    ["question", "scalar", "value", "model", "model"],
    ["answer", "list:field:name:key", "", "model", "model"],
    ["adapter", "scalar", "text:40+setting", "model", ""],
    ["outcome", "scalar", "text:40", "answer end", "answer end"],
    ["reason", "scalar", "text:80:answer", "answer end", ""],
    ["progress", "object:progress", "", "action each flow", ""],
    ["retry", "object:retry", "", "action flow", ""],
    ["limit", "scalar", "duration:30d:model:60s+", "action wait ask flow model", ""],
    ["first", "scalar", "first", "each", "each"],
    ["steps", "list:step:id:id", "", "each", "each"],
    ["branches", "list:branch:name:", "", "parallel", "parallel"],
    ["next", "scalar", "step", "action each parallel wait tell script flow model", ""],
    ["yes", "scalar", "step", "ask", ""],
    ["no", "scalar", "step", "ask", ""],
    ["otherwise", "scalar", "step", "choose", ""],
    ["late", "scalar", "step", "action wait ask flow", ""],
    ["failed", "scalar", "step", "action each parallel wait tell script flow model", ""]
  ],
  "case": [
    ["name", "scalar", "text:40", "", "*"],
    ["is", "scalars", "value", "", ""],
    ["not", "scalars", "value", "", ""],
    ["least", "scalar", "number+", "", ""],
    ["most", "scalar", "number+", "", ""],
    ["set", "scalar", "bool", "", ""],
    ["next", "scalar", "step", "", ""]
  ],
  "branch": [
    ["name", "scalar", "text:40", "", "*"],
    ["first", "scalar", "first", "", "*"],
    ["steps", "list:step:id:id", "", "", "*"]
  ],
  "field": [
    ["name", "scalar", "", "", "*"],
    ["type", "scalar", "word:choice|number|text", "", "*"],
    ["values", "scalars", "text:60", "", ""],
    ["least", "scalar", "number", "", ""],
    ["most", "scalar", "number", "", ""]
  ],
  "retry": [
    ["times", "scalar", "int:1:10", "", "*"],
    ["wait", "scalar", "duration", "", ""],
    ["longest", "scalar", "duration", "", ""]
  ],
  "progress": [
    ["done", "scalar", "value", "", "*"],
    ["of", "scalar", "value", "", "*"]
  ]
}
`;
