package routing

// PhotoEditRule tells a request to change a photo from a question about it. The page applies it, because
// the page runs the edit, so both patterns must mean the same in RE2 and in JavaScript. Both ignore case.
type PhotoEditRule struct {
	Match  string `json:"match"`
	Except string `json:"except"` // work on what the picture says, which the chat model does
}

// PhotoEdit is cautious on purpose: an edit unloads the chat model and takes a minute, while a missed one
// still gets an answer that names the command (see hintFor).
var PhotoEdit = PhotoEditRule{
	Match: `^\s*(?:(?:please|pls|kindly|hi|hey|ok|okay|now|then|and|also|just|(?:can|could|would|will) (?:you|u)|i (?:want|need) (?:you )?to|i(?:['’]d| would) like (?:you )?to|help me(?: to)?|try to)[\s,]+)*` +
		`(?:(?:add|adding|put|remove|erase|replace|swap|blur|sharpen|brighten|darken|lighten|colou?ri[sz]e|recolou?r|retouch|restore|enhance|edit|modify)\s+\S` +
		`|(?:change|make|turn|convert|transform|give|dress|paint|colou?r)\s+(?:the|this|that|it|her|him|them|his|their|its|my|everyone|everything)\b)`,
	Except: `\b(?:add(?:ing)? up|sum|totals?|tables?|lists?|summary|summari[sz]e|captions?|titles?|descriptions?|describe|explain|tell me|why` +
		`|text|words?|sentences?|paragraphs?|translat\w*|english|numbers?|prices?|amounts?|columns?|rows?|steps?|notes?|comments?|e-?mail|post|story|poem|recipe|formula|equation` +
		`|code|json|csv|html|css|sql|markdown|latex|python|golang|javascript|typescript|functions?|loops?|variables?|methods?|class|query|bugs?|errors?|tests?` +
		`|shorter|longer|simpler|clearer|faster)\b`,
}

// StyleReference finds requests that name the attached picture as an example of a look, such as "a fox in
// this style", instead of a picture to change. The page applies it to /generate-image, after Match above:
// "add a hat in the same style" stays an edit. Like above, it must mean the same in RE2 and in JavaScript.
const StyleReference = `\b(?:(?:this|that|the same|the attached|a matching|a similar|its|their)(?:\s+[a-z-]+){0,2}?\s+(?:style|theme|look|aesthetic|vibe)` +
	`|(?:style|theme|look|aesthetic|vibe)\s+(?:of|from|in|as)\s+(?:the|this|that|these|those|my)(?:\s+[a-z-]+){0,2}?\s+(?:images?|pictures?|photos?|examples?|references?|attachments?|screenshots?|posts?|slides?))\b`
