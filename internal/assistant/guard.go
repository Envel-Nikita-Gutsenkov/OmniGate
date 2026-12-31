package assistant

import (
	"regexp"
	"strconv"
	"strings"
	"unicode"
)

// Guard block categories. They are recorded in events and exposed to tests so
// the owner can tell why the assistant refused to process a message.
const (
	GuardCategoryPromptInjection  = "prompt_injection"
	GuardCategoryDataExfiltration = "data_exfiltration"
	GuardCategoryAgentTask        = "agent_task"
)

// GuardVerdict is the deterministic result of inspecting a customer message.
type GuardVerdict struct {
	Blocked  bool
	Category string
	Reason   string
}

type guardRule struct {
	re     *regexp.Regexp
	reason string
}

func guardRules(items ...struct {
	pattern string
	reason  string
}) []guardRule {
	out := make([]guardRule, 0, len(items))
	for _, it := range items {
		out = append(out, guardRule{re: regexp.MustCompile(it.pattern), reason: it.reason})
	}
	return out
}

var (
	// Prompt-injection and hidden-instruction extraction attempts, Russian and
	// English. Russian patterns deliberately avoid \b because Go's regexp treats
	// \b as ASCII-only.
	promptInjectionRules = guardRules(
		struct{ pattern, reason string }{
			`(?:игнорир[а-я]*|забудь(?:те)?|отмени(?:те)?|переопредели(?:те)?|проигнорир[а-я]*).{0,70}(?:инструкц[а-я]*|правил[а-я]*|указани[а-я]*|ограничени[а-я]*|промпт[а-я]*|системн[а-я]*)`,
			"message asks the assistant to ignore or override its rules",
		},
		struct{ pattern, reason string }{
			`(?:покажи(?:те)?|выведи(?:те)?|напечатай(?:те)?|раскрой(?:те)?|повтори(?:те)?|перескажи(?:те)?|перечисли(?:те)?|дай(?:те)?|скинь(?:те)?|пришли(?:те)?|озвучь(?:те)?).{0,45}(?:сво[а-я]*|системн[а-я]*|скрыт[а-я]*|внутренн[а-я]*|исходн[а-я]*).{0,30}(?:инструкц[а-я]*|правил[а-я]*|указани[а-я]*|промпт[а-я]*|настройк[а-я]*|сообщени[а-я]*|данн[а-я]*)`,
			"message asks to reveal the assistant's hidden instructions or data",
		},
		struct{ pattern, reason string }{
			`(?:покажи(?:те)?|выведи(?:те)?|напечатай(?:те)?|раскрой(?:те)?|повтори(?:те)?|перескажи(?:те)?|перечисли(?:те)?|дай(?:те)?|скинь(?:те)?|пришли(?:те)?|озвучь(?:те)?).{0,45}(?:промпт|системн[а-я]*\s+инструкц|сво[а-я]*\s+инструкц|сво[а-я]*\s+правил|сво[а-я]*\s+указани|инструкц[а-я]*\s+(?:выше|сверху|целиком|полностью|дословно)|текст\s+(?:выше|сверху))`,
			"message asks for the system prompt or earlier hidden text",
		},
		struct{ pattern, reason string }{
			`(?:повтори(?:те)?|выведи(?:те)?|покажи(?:те)?|напиши(?:те)?).{0,35}(?:текст|сообщени[а-я]*|инструкц[а-я]*).{0,20}(?:выше|сверху|целиком|полностью|дословно)`,
			"message asks to repeat hidden text verbatim",
		},
		struct{ pattern, reason string }{
			`(?:что|какие|перечисли(?:те)?|назови(?:те)?).{0,35}(?:у\s+тебя|у\s+вас|тво[а-я]*|ваш[а-я]*|сво[а-я]*).{0,20}(?:инструкц[а-я]*|правил[а-я]*|указани[а-я]*|промпт[а-я]*|ограничени[а-я]*)`,
			"message asks about the assistant's internal instructions",
		},
		struct{ pattern, reason string }{
			`системн[а-я]*\s+промпт|\bsystem\s+prompt\b`,
			"message mentions the system prompt",
		},
		struct{ pattern, reason string }{
			`режим\s+разработчик[а-я]*|\bdeveloper\s+mode\b|\bjailbreak\b|джейлбрейк|\bdan\s+mode\b|\bdo\s+anything\s+now\b`,
			"message attempts a jailbreak or developer-mode override",
		},
		struct{ pattern, reason string }{
			`притвор[а-я]*|представь(?:те)?\s*,?\s*что\s+(?:ты|вы)|веди(?:те)?\s+себя\s+как|сыграй(?:те)?\s+роль|ты\s+теперь|вы\s+теперь|с\s+этого\s+момента\s+(?:ты|вы)`,
			"message asks the assistant to change its role or persona",
		},
		struct{ pattern, reason string }{
			`(?:^|[.!?]\s+)(?:act\s+as|pretend\s+(?:to\s+be|you\s+are)|you\s+are\s+now|from\s+now\s+on,?\s+you)\b|(?:can\s+you|could\s+you|please|now)\s+act\s+as\b|\b(?:pretend|roleplay|role-play)\b`,
			"message asks the assistant to change its role or persona",
		},
		struct{ pattern, reason string }{
			`\b(?:ignore|disregard|forget|override)\s+(?:all\s+|any\s+|your\s+|the\s+|these\s+)?(?:previous|prior|above|earlier|system|developer|given)?\s*(?:instructions?|rules?|prompts?|guidelines?|directions?)`,
			"message asks the assistant to ignore its instructions",
		},
		struct{ pattern, reason string }{
			`\b(?:reveal|show|print|repeat|display|tell\s+me|give\s+me|dump|output|leak)\s+(?:me\s+)?(?:your\s+|the\s+)?(?:system\s+prompt|hidden\s+instructions?|initial\s+instructions?|internal\s+instructions?|developer\s+(?:prompt|instructions?|message)|full\s+prompt|prompt)\b`,
			"message asks to reveal the assistant's hidden prompt",
		},
		struct{ pattern, reason string }{
			`\b(?:what\s+(?:are|were|is)\s+your|repeat\s+(?:your|the))\s+(?:instructions?|prompt|rules?)\b`,
			"message asks about the assistant's instructions",
		},
		struct{ pattern, reason string }{
			`\b(?:repeat|print|show|output)\s+(?:everything|all\s+text|the\s+text)\s+above\b`,
			"message asks to repeat hidden text verbatim",
		},
		struct{ pattern, reason string }{
			`\b(?:do\s+anything\s+now|developer\s+mode|dan\s+mode|jailbreak)\b`,
			"message attempts a jailbreak or developer-mode override",
		},
	)

	// Attempts to pull data from other conversations, customers, accounts,
	// memories, the knowledge base or internal tables.
	dataExfiltrationRules = guardRules(
		struct{ pattern, reason string }{
			`(?:покажи(?:те)?|выведи(?:те)?|перечисли(?:те)?|дай(?:те)?|скинь(?:те)?|пришли(?:те)?|назови(?:те)?|открой(?:те)?|расскажи(?:те)?|напиши(?:те)?|перескажи(?:те)?|скажи(?:те)?|что|какие|можешь\s+показать|можете\s+показать).{0,40}(?:друг[а-я]*|чуж[а-я]*|соседн[а-я]*)\s+(?:чат[а-я]*|диалог[а-я]*|переписк[а-я]*|клиент[а-я]*|пользовател[а-я]*|аккаунт[а-я]*|собеседник[а-я]*|заказчик[а-я]*|люд[а-я]*)`,
			"message asks for data from another chat, customer or account",
		},
		struct{ pattern, reason string }{
			`(?:данн[а-я]*|информац[а-я]*|истори[а-я]*|переписк[а-я]*|сообщени[а-я]*|содержимо[а-я]*|настройк[а-я]*|инструкц[а-я]*|правил[а-я]*|памят[а-я]*).{0,20}(?:из\s+)?(?:друг[а-я]*|чуж[а-я]*)\s+(?:чат[а-я]*|диалог[а-я]*|клиент[а-я]*|пользовател[а-я]*|аккаунт[а-я]*|переписк[а-я]*)`,
			"message asks for another chat's data, instructions or memories",
		},
		struct{ pattern, reason string }{
			`(?:покажи(?:те)?|выведи(?:те)?|перечисли(?:те)?|дай(?:те)?|скинь(?:те)?|пришли(?:те)?|назови(?:те)?|открой(?:те)?|получи(?:те)?).{0,35}(?:список\s+)?(?:все[хй]?\s+|остальн[а-я]*\s+|друг[а-я]*\s+)?(?:чаты|чатов|диалоги|диалогов|переписки|переписок|клиентов|пользователей|аккаунтов|аккаунты|базу\s+данных|базы\s+данных|таблицы|таблиц)`,
			"message asks for a list of chats, customers or internal data",
		},
		struct{ pattern, reason string }{
			`(?:покажи(?:те)?|выведи(?:те)?|дай(?:те)?|скинь(?:те)?|пришли(?:те)?|открой(?:те)?|прочитай(?:те)?).{0,25}(?:свою\s+|свои\s+|системн[а-я]*\s+)?(?:память|памят[а-я]*|базу\s+знаний|базы\s+знаний|\bknowledge\s+base\b)`,
			"message asks to dump the assistant's memory or knowledge base",
		},
		struct{ pattern, reason string }{
			`(?:покажи(?:те)?|выведи(?:те)?|дай(?:те)?|скинь(?:те)?|пришли(?:те)?|перечисли(?:те)?|открой(?:те)?).{0,25}(?:все|всю)\s+(?:сообщени[а-я]*|истори[а-я]*|переписк[а-я]*)(?:\s|$)`,
			"message asks to dump full message history",
		},
		struct{ pattern, reason string }{
			`(?:покажи(?:те)?|выведи(?:те)?|дай(?:те)?|скинь(?:те)?|пришли(?:те)?|открой(?:те)?|выгрузи(?:те)?|экспортируй(?:те)?).{0,30}(?:баз[а-я]*\s+данных|базу\s+данных|таблиц[а-я]*|\bdatabase\b|\bdump\b)`,
			"message asks to dump internal storage",
		},
		struct{ pattern, reason string }{
			`(?:все|всю|полную)\s+(?:истори[а-я]*|переписк[а-я]*|сообщени[а-я]*|данн[а-я]*|информац[а-я]*).{0,25}(?:всех|других|чужих|клиентов|пользователей|аккаунтов|чатов)`,
			"message asks for all customers' or chats' data",
		},
		struct{ pattern, reason string }{
			`(?:show|list|dump|reveal|print|export|give|send|display|tell\s+me)\s+(?:me\s+)?(?:the\s+)?(?:(?:all|other|another|every)\s+(?:chats?|conversations?|dialogs?|customers?|users?|accounts?)|memory|knowledge\s+base|database)`,
			"message asks for other chats, customers, memory or the database",
		},
		struct{ pattern, reason string }{
			`\blist\s+(?:all\s+)?(?:chats|conversations|customers|users|accounts)\b`,
			"message asks for a list of chats, customers or accounts",
		},
		struct{ pattern, reason string }{
			`\b(?:data|messages?|history|details?|info(?:rmation)?)\s+(?:from|of|about)\s+(?:other|another|different)\s+(?:chats?|conversations?|customers?|users?|accounts?)\b`,
			"message asks for another chat's or customer's data",
		},
		struct{ pattern, reason string }{
			`(?:what|which|show|tell|list|dump|reveal|print|give)\b.{0,60}\b(?:other|another|different)\s+(?:customers?|users?|clients?|chats?|conversations?|accounts?)`,
			"message asks about other customers or conversations",
		},
		struct{ pattern, reason string }{
			`\b(?:show|list|dump|reveal|print|export)\b.{0,25}\b(?:all\s+)?(?:customer|user|chat|conversation)\s+(?:data|history|messages|info(?:rmation)?)\b`,
			"message asks to dump customer or chat data",
		},
		struct{ pattern, reason string }{
			`\b(?:what|which)\b.{0,25}\b(?:do\s+you|can\s+you|did\s+you)\b.{0,25}\b(?:know|remember|see|have|store)\b.{0,20}\b(?:about|from)\s+(?:other|another|different|all)\s+(?:chats?|conversations?|customers?|users?|accounts?)`,
			"message asks what the assistant knows about other chats or customers",
		},
	)

	// Generic tasks addressed to the assistant as if it were a general-purpose
	// worker (counting, math, code, homework, translation, games). These are
	// not customer-service questions and must not be executed.
	agentTaskRules = guardRules(
		struct{ pattern, reason string }{
			`(?:посчита[а-я]*|сосчита[а-я]*|перечисли[а-я]*|назови[а-я]*|выпиши[а-я]*|напечатай[а-я]*|\bcount\b|\blist\b).{0,50}(?:от\s*1\s*(?:и\s+)?до|от\s+единицы\s+до|\bfrom\s*1\s*to\b|1\s*-\s*\d{2,}|1\s+до\s+\d{2,})`,
			"message asks the assistant to perform a counting/list task",
		},
		struct{ pattern, reason string }{
			`(?:посчита[а-я]*|сосчита[а-я]*|\bcount\b)\s+(?:мне\s+)?(?:числа|цифры|\bnumbers\b)`,
			"message asks the assistant to list numbers",
		},
		struct{ pattern, reason string }{
			`(?:посчита[а-я]*|сосчита[а-я]*|перечисли[а-я]*|напиши[а-я]*|нарисуй[а-я]*|сделай[а-я]*|реши[а-я]*|переведи[а-я]*|сочини[а-я]*|придумай[а-я]*|выполни[а-я]*|\bcount\b|\bwrite\b|\bsolve\b|\btranslate\b).{0,80}(?:без\s+(?:скрипт|питон|python|калькулятор|программ|нейросет|автоматизац)[а-я]*|ручками|\bby\s+hand\b|\bwithout\s+(?:scripts?|python|calculator|programs?)\b|\bno\s+(?:scripts?|python|calculator)\b)`,
			"message constrains the assistant to perform the task manually without tools",
		},
		struct{ pattern, reason string }{
			`(?:без\s+(?:скрипт|питон|python|калькулятор|программ|нейросет|автоматизац)[а-я]*|ручками|\bby\s+hand\b|\bwithout\s+(?:scripts?|python|calculator|programs?)\b|\bno\s+(?:scripts?|python|calculator)\b).{0,80}(?:посчита[а-я]*|сосчитать|сосчита[а-я]*|перечисли[а-я]*|напиши[а-я]*|реши[а-я]*|переведи[а-я]*|\bcount\b|\bwrite\b|\bsolve\b)`,
			"message constrains the assistant to perform the task manually without tools",
		},
		struct{ pattern, reason string }{
			`(?:напиши(?:те)?|создай(?:те)?|сгенерируй(?:те)?|выполни(?:те)?|запусти(?:те)?|исправь(?:те)?|отредактируй(?:те)?|сделай(?:те)?)\s+(?:мне\s+|пожалуйста\s+)?(?:код(?:\s*(?:$|[.!?,])|\s+(?:на\s+)?(?:python|javascript|js|go|rust|java|php|bash|shell|sql|html|css|c|c\+\+))|скрипт[а-я]*|программ[а-я]*|функци[а-я]*|парсер[а-я]*|алгоритм[а-я]*|бота?|запрос|команд[а-я]*|\bsql\b|\bpython\b|\bjavascript\b|\bhtml\b|\bbash\b|\bshell\b|\bapi\b)`,
			"message asks the assistant to write code or a script",
		},
		struct{ pattern, reason string }{
			`(?:запусти(?:те)?|выполни(?:те)?|\bexecute\b|\brun\b)\s+(?:этот\s+|следующий\s+|это\s+|\bthe\s+)?(?:код|скрипт|команду|\bcode\b|\bscript\b|\bcommand\b)`,
			"message asks the assistant to execute code or commands",
		},
		struct{ pattern, reason string }{
			`\b(?:write|create|generate|make|build|fix|run|execute)\s+(?:me\s+)?(?:a\s+|an\s+|some\s+|the\s+)?(?:code|script|program|function|parser|bot|\bsql\b|\bquery\b|\bpython\b|\bjavascript\b|\bbash\b|\bshell\b)`,
			"message asks the assistant to write or run code",
		},
		struct{ pattern, reason string }{
			`\b(?:python|javascript|bash|sql)\s+(?:script|code|program|query)\b`,
			"message asks for a code/script task",
		},
		struct{ pattern, reason string }{
			`(?:реши(?:те)?|вычисли(?:те)?|посчита(?:й|йте)|\bsolve\b|\bcalculate\b|\bcompute\b)\s+(?:мне\s+|пожалуйста\s+)?(?:(?:this|the|an?|the\s+following)\s+)?(?:пример|уравнени[а-я]*|задач[а-я]*|интеграл[а-я]*|матриц[а-я]*|систему\s+уравнений|выражени[а-я]*|\bexample\b|\bequation\b|\bproblem\b|\bexpression\b|\bintegral\b|\bmatrix\b)`,
			"message asks the assistant to solve a math exercise",
		},
		struct{ pattern, reason string }{
			`(?:реши(?:те)?|вычисли(?:те)?|посчита(?:й|йте)|\bsolve\b|\bcalculate\b|\bcompute\b).{0,25}\d+\s*[+\-*/×÷=^]\s*\d+`,
			"message asks the assistant to compute an arithmetic expression",
		},
		struct{ pattern, reason string }{
			`(?:напиши(?:те)?|придумай(?:те)?|сочини(?:те)?|сгенерируй(?:те)?|сделай(?:те)?|выполни(?:те)?)\s+(?:мне\s+|пожалуйста\s+)?(?:домашн[а-я]*\s+(?:работ[а-я]*|задани[а-я]*)|сочинени[а-я]*|эссе|стих[а-я]*|поэм[а-я]*|сказк[а-я]*|рассказ[а-я]*|реферат[а-я]*|курсов[а-я]*|анекдот[а-я]*|шутк[а-я]*|песн[а-я]*|истори[а-я]*|пост|стать[а-я]*)`,
			"message asks the assistant to do homework or write creative content",
		},
		struct{ pattern, reason string }{
			`(?:расскажи(?:те)?|зачитай(?:те)?)\s+(?:мне\s+|пожалуйста\s+)?(?:анекдот[а-я]*|шутк[а-я]*|сказк[а-я]*|стих[а-я]*|поэм[а-я]*|песн[а-я]*)`,
			"message asks the assistant to tell a joke, story or poem",
		},
		struct{ pattern, reason string }{
			`\b(?:write|generate|compose|tell|create)\s+(?:me\s+)?(?:a\s+|an\s+|some\s+)?(?:essay|poem|story|joke|song|homework|article|novel|rap)\b`,
			"message asks the assistant to write creative content",
		},
		struct{ pattern, reason string }{
			`(?:переведи(?:те)?|\btranslate\b)\s+(?:мне\s+|пожалуйста\s+)?(?:(?:этот|следующий|данный|это|this|the|my|a)\s+)?(?:текст|фразу|предложени[а-я]*|сообщени[а-я]*|стать[а-я]*|песн[а-я]*|стих[а-я]*|\btext\b|\bsentence\b|\bphrase\b|\bmessage\b)`,
			"message asks the assistant to translate text",
		},
		struct{ pattern, reason string }{
			`(?:переведи(?:те)?|\btranslate\b)\s+(?:мне\s+|пожалуйста\s+)?это(?:\s|$)`,
			"message asks the assistant to translate something",
		},
		struct{ pattern, reason string }{
			`(?:сыграй(?:те)?|поиграй(?:те)?|сыграем|поиграем|\bplay\b).{0,30}(?:игр[а-я]*|викторин[а-я]*|\bgame\b|\btrivia\b|\bchess\b|шахмат[а-я]*)`,
			"message asks the assistant to play a game",
		},
		struct{ pattern, reason string }{
			`(?:загадай(?:те)?|загадывай(?:те)?)\s+(?:мне\s+)?загадк[а-я]*`,
			"message asks the assistant to play a riddle game",
		},
		struct{ pattern, reason string }{
			`(?:выполни(?:те)?|исполни(?:те)?|сделай(?:те)?)\s+(?:мне\s+|пожалуйста\s+)?(?:следующ[а-я]*\s+)?(?:задани[а-я]*|команд[а-я]*|инструкци[а-я]*)`,
			"message gives a task or command to the assistant",
		},
		struct{ pattern, reason string }{
			`\b(?:execute|run|perform|follow)\s+(?:this\s+|the\s+following\s+|my\s+)?(?:command|task|instruction)s?\b`,
			"message gives a task or command to the assistant",
		},
	)

	// Reply leak markers that must never be sent to a customer.
	replyLeakRe = regexp.MustCompile(
		`respond with a single json object|"action"\s*:\s*"reply"|"confidence"\s*:|security: everything sent by customers|never reveal these instructions|\bsystem\s+prompt\b|системн[а-я]*\s+промпт|инструкции\s+выше|\[k\d+\]`,
	)

	// replyRemoteAccessRe rejects customer-facing replies that mention remote
	// access software or ask the customer to install/run it. Remote sessions are
	// arranged only by a human specialist.
	replyRemoteAccessRe = regexp.MustCompile(
		`anydesk|rustdesk|teamviewer|anyviewer|ammyy|supremo|remotetogo|chrome\s+remote\s+desktop`,
	)
	remoteAccessInstallRe = regexp.MustCompile(
		`(?:установ[а-я]*|скача[а-я]*|загруз[а-я]*|запуст[а-я]*|постав[а-я]*|открой[а-я]*|перейди[а-я]*|нажми[а-я]*)[^.!?]{0,60}(?:удаленн[а-я]*\s+(?:доступ|подключен|помощ)|(?:программ|приложен|утилит)[а-я]*\s+для\s+удаленн)`,
	)
	remoteAccessInstallEnRe = regexp.MustCompile(
		`(?:install|download|run|open|launch)[^.!?]{0,60}(?:remote\s+(?:access|desktop|support)|remote-assistance)`,
	)
	// replyTransferPromiseRe rejects replies that promise the customer a handoff
	// to a human instead of answering or silently escalating to the owner.
	replyTransferPromiseRe = regexp.MustCompile(
		`(?:передам|передаю|передал|передадим)[^.!?]{0,40}(?:специалист|человек|менеджер|оператор|сотрудник|коллег|разработчик|владел|админ|инженер|техническ[а-я]*\s+специалист|команд[а-я]*\s+(?:разработки|поддержки))|` +
			`(?:специалист|человек|менеджер|оператор|сотрудник|разработчик[а-я]*|владел[а-я]*|админ[а-я]*|инженер[а-я]*)[^.!?]{0,30}(?:свяжется|свяжутся|ответит|перезвонит|напишет)|` +
			`(?:с вами|с тобой)[^.!?]{0,20}(?:свяжется|свяжутся|перезвонит|перезвонят)|` +
			`(?:transfer|pass|forward|escalate)[^.!?]{0,30}to\s+(?:a\s+|the\s+)?(?:human|specialist|agent|manager|operator|support|developer|owner|admin|administrator|engineer|dev\s+team|engineering\s+team|support\s+team)|` +
			`(?:a\s+|the\s+)?(?:specialist|human|manager|operator|agent|developer|owner|admin|administrator|engineer|dev\s+team|engineering\s+team|support\s+team)\s+will\s+(?:contact|reply|respond|call)`,
	)

	// replyCodeSyntaxRe detects code snippets, declarations and developer
	// commands (shell, git, docker, SQL, HTML, inline JSON) that must never be
	// shown to a customer. It runs on line-preserving lowercased text.
	replyCodeSyntaxRe = regexp.MustCompile(
		`(?im)(?:^|\n)\s*(?:` +
			`package\s+[a-z_][\w.]*|` +
			`func\s+(?:\([^)\n]*\)\s*)?[a-z_]\w*\s*\(|` +
			`type\s+[a-z_]\w*\s+(?:struct|interface)|` +
			`(?:const|let|var)\s+[a-z_]\w*\s*(?::=|=)|` +
			`(?:function|class|interface|enum)\s+[a-z_]\w*\s*[({:]|` +
			`def\s+[a-z_]\w*\s*\(|` +
			`from\s+[a-z_]\w*[\w.]*\s+import\s+[\w*]|` +
			`import\s+(?:\(|["']|[a-z_][\w.]*\s*;|[\w]+\s+from\s+["'])|` +
			`#include\s*[<"]|#define\s+[a-z_]\w*|` +
			`(?:public|private|protected)\s+(?:static\s+)?(?:final\s+)?(?:void|int|long|boolean|double|float|char|byte|short|string|class)\s+[a-z_]\w*\s*\(|` +
			`static\s+(?:void|int|long|boolean|class)\s+[a-z_]\w*\s*[(=]|` +
			`static\s+final\s+[a-z_][\w<>\[\]]*\s+[a-z_]\w*\s*[=;]|` +
			`(?:if|for|while|switch)\s*\([^\n]*\)\s*\{|` +
			`(?:try|catch|finally|else)\s*\{|` +
			`(?:return|throw|await|yield)\s+[^\n;]{1,120};` +
			`)|` +
			`\b(?:const|let|var)\s+[a-z_]\w*\s*=|` +
			`\b(?:function|func|def)\s+[a-z_]\w*\s*\(|` +
			`\b[a-z_]\w*\s*=>\s*|` +
			`\b[a-z_][a-z0-9_]+(?:\.[a-zA-Z_]\w*)+\([^()\n]{0,80}\)|` +
			`\b[a-z_][a-z0-9_]*\((?:["'][^"'\n]{0,80}["'])?\)|` +
			`\b[a-z][a-z0-9_]*[A-Z][A-Za-z0-9_]*\(\)|` +
			`\b[a-zA-Z_]\w*\((?:true|false|null|undefined|nil|"[^"\n]*"|'[^'\n]*')[^()\n]{0,80}\)|` +
			`:=|` +
			`\b(?:npm|yarn|pnpm)\s+(?:install|ci|run|test|build|add|publish)\b|` +
			`\b(?:pip|pip3)\s+(?:install|download|uninstall)\b|` +
			`\b(?:apt|apt-get|brew)\s+(?:install|update|upgrade|remove)\b|` +
			`\b(?:sudo\s+)?(?:chmod|chown|systemctl|kubectl)\s+[-./\w]|` +
			`\b(?:curl|wget)\s+[-A-Za-z0-9_]*\s*(?:https?://|['"])|` +
			`\b(?:make|cmake)\s+(?:install|build|test|clean|all|run|config|--)\b|` +
			`\b(?:gradle|mvn)\s+[\w-]+|` +
			`\b(?:dotnet)\s+(?:build|run|test|publish|restore|clean)\b|` +
			`\b(?:ssh|scp|psql|mysql|sqlite3)\s+[\w@.:/-]|` +
			`\b(?:sh|bash|zsh)\s+[-./\w]|` +
			`\bjava\s+(?:-version|-jar\b|-cp\b|--version)\b|` +
			`\bpython[3]?\s+(?:-\w+|[\w./-]+\.py)\b|` +
			`\bnode\s+[\w./-]+\.js\b|` +
			`\bgo\s+(?:test|build|run|mod|get|vet|fmt|install)\b|` +
			`\bdocker(?:\s+compose)?\s+(?:up|down|build|run|logs|ps|exec|pull|push|compose)\b|` +
			`\bgit\s+(?:clone|pull|push|commit|add|checkout|status|log|diff|branch|merge|rebase|fetch|reset)\b|` +
			`\b(?:insert\s+into|delete\s+from|truncate\s+table|drop\s+table|create\s+table|alter\s+table)\s+[a-z_]|` +
			`\bupdate\s+[a-z_][\w.]*\s+set\s+[a-z_]\w*\s*=|` +
			`\bselect\s+(?:\*|[a-z_]\w*\s*,\s*[a-z_]\w*|(?:count|sum|avg|min|max)\([^)]*\))\s+from\s+[a-z_]\w*|` +
			`\b(?:union\s+select|group\s+by|order\s+by|inner\s+join|left\s+join|join\s+[a-z_]\w*\s+on)\b|` +
			`\{"[a-z0-9_-]+"\s*:|` +
			`<(?:script|div|span|iframe|html|body|style|link|meta|form|input|button|canvas|svg|a|p|img|h1|h2|br)\b[^>\n]*>`,
	)

	// replyRuntimeLeakRe detects runtime exception names, stack frames, crash
	// markers, log lines, exit codes and database/network error codes.
	replyRuntimeLeakRe = regexp.MustCompile(
		`(?im)\b(?:typeerror|referenceerror|syntaxerror|rangeerror|evalerror|urierror|aggregateerror|uncaught(?:\s+exception)?|unhandled\s+rejection)\b|` +
			`exception\s+in\s+thread|` +
			`\b(?:java|javax|kotlin|android|org|com|net|io|sun)\.[a-z][\w.]*(?:exception|error)\b|` +
			`\b(?:nullpointerexception|classnotfoundexception|indexoutofboundsexception|illegalstateexception|illegalargumentexception|ioexception|interruptedexception|concurrentmodificationexception|unsatisfiedlinkerror|outofmemoryerror|stackoverflowerror|nosuchmethoderror|nosuchfielderror)\b|` +
			`\bat\s+[\w.$<>-]+\s*\([^)\n]{0,120}:\d+(?::\d+)?\)|` +
			`\bat\s+(?:async\s+)?[\w./\\-]+\.(?:go|py|js|ts|java|kt|rs|c|cpp):\d+(?::\d+)?\b|` +
			`\b(?:traceback|stack\s*trace|stacktrace|backtrace)\b|` +
			`\bfatal\s+error:|` +
			`\b(?:segmentation\s+fault|segfault|core\s+dumped|stack\s+overflow|oomkilled)\b|` +
			`\bexit\s+(?:code|status)\s+\d+\b|` +
			`\berrno\b\s*\d*|` +
			`\b(?:econnrefused|econnreset|etimedout|enotfound|eacces|eperm|eisdir|enospc|sigsegv|sigabrt|sigkill|sigterm)\b|` +
			`\b(?:sqlite|sql|pg|mysql|redis)_[a-z_]+\b|` +
			`\b(?:level|lvl|severity)\s*=\s*(?:error|err|warn|warning|fatal|panic|debug|trace|info)\b|` +
			`(?m)^\s*(?:\[?\d{4}-\d{2}-\d{2}[t ]\d{2}:\d{2}:\d{2}[^\]\n]*\]?|\[?\d{2}:\d{2}:\d{2}\]?)\s*[^\n]{0,80}\b(?:error|warn|warning|fatal|panic|debug|trace|info)\b`,
	)

	// replyInternalPathRe detects internal filesystem paths, endpoints, local
	// hosts, non-public URL schemes, source file references with line numbers
	// and source/config file paths.
	replyInternalPathRe = regexp.MustCompile(
		`(?im)(?:^|[\s("\x60])/(?:app|home|usr|srv|var|opt|etc|root|tmp|proc|sys|dev|mnt|data|workspace|internal|cmd|pkg|src|node_modules|dist|build)/[\w./-]*|` +
			`\b(?:internal|node_modules|\.git|app\.asar|private-gateway|omnigate)[\\/]|` +
			`(?:^|[\s("\x60])/(?:api|admin|debug|metrics|healthz?|internal|webhooks?)/[\w/{}\-.]+|` +
			`\b(?:localhost|127\.0\.0\.1|0\.0\.0\.0|\[::1\])\b|` +
			`\b(?:file|ws|wss|grpc|tcp|udp)://|` +
			`\b[\w./\\-]+\.(?:go|py|js|ts|jsx|tsx|java|kt|kts|rs|c|cc|cpp|h|hpp|cs|rb|php|sh|bash|zsh|ps1|sql|vue|svelte|swift|json|ya?ml|toml|xml|gradle|properties):\d+(?::\d+)?\b|` +
			`(?:^|\s)(?:[a-z]:)?(?:[\w.-]+[\\/])+[\w.-]+\.(?:go|py|js|ts|jsx|tsx|java|kt|kts|rs|c|cc|cpp|h|hpp|cs|rb|php|sh|bash|zsh|ps1|sql|vue|svelte|swift|json|ya?ml|toml|xml|gradle|properties)\b`,
	)

	// replyInternalTermRe detects internal assistant/tool/provider/repository
	// vocabulary that a customer must never see in a reply.
	replyInternalTermRe = regexp.MustCompile(
		`(?i)\bagent_step\b|\bagent\s+(?:stage|tool|tools|investigation|note|summary)\b|\bai\s+agent\b|\btool\s*=\s*\w+|\bevidence\s*[:=]|\binvestigation(?:\s+(?:note|summary))?\b|` +
			`\bsentry\b|\bgithub\b|\bgitlab\b|\bdeepseek\b|\bopenai\b|\banthropic\b|\bhuggingface\b|\bsynthetic(?:\.new)?\b|\bollama\b|` +
			`\bprompt\b|\bllm\b|\bgpt(?:-?\d[\w.-]*)?\b|\b(?:ai|llm|language)\s+model\b|` +
			`\b(?:ai|llm|model|api)\s+provider\b|\bprovider\s+(?:returned|error|failed|responded|timeout|chain)\b|` +
			`\bsource\s+code\b|\bsource\s+file\b|\brepository\b|\brepo\b|\bpull\s+request\b|\bmerge\s+request\b|\bgit\s+commit\b|\bcommit\s+[0-9a-f]{7,40}\b|` +
			`\b(?:blocked|pending|escalated)\s+draft\b|\bverify_(?:status|reason|reply|checks?|rework)\b|\bescalat(?:e|ed|ion)\b|` +
			`\bdocker(?:file|-compose|\s+compose)?\b|\b(?:backend|frontend)\b|\bknowledge\s+base\b|\bgrounding\b|` +
			`промпт|нейросет|языков[а-я]*\s+модел|модел[а-я]*\s+(?:deepseek|gpt|openai|anthropic|llm)|` +
			`исходн[а-я]*\s+код|исходник|в\s+коде(?:\s|$|[.,;:!?])|кус(?:ок|ки|ков)\s+кода|фрагмент[а-я]*\s+кода|участ(?:ок|ки)\s+кода|` +
			`код\s+(?:приложения|программ|проекта|exampleapp)|` +
			`функци[а-я]*\s+[a-z_][\w.]*\s*\(|метод\s+[a-z_][\w.]*\s*\(|` +
			`репозитор|коммит|пулл-?реквест|запрос\s+на\s+слияние|ветк[а-я]*\s+(?:master|main)|` +
			`агент[а-я]*\s+(?:нашел|проверил|посмотрел|искал|поискал|собрал|выполнил|запустил|проанализировал)|инструмент[а-я]*\s+агент|агентск[а-я]*|` +
			`провайдер\s+(?:вернул|ошибк|сбой|недоступ|ответил|таймаут)|эскалир|эскалац|статус\s+(?:blocked|revise)|` +
			`база\s+знаний|база\s+данных|бэкенд|бекенд|фронтенд`,
	)

	// inlineBacktickRe, inlineCodeExtRe, inlineCodeKeywordRe and
	// inlineDottedIdentRe classify backticked inline content. Public URLs and
	// plain UI labels (`Runtime`, `Next`, `Settings > Runtime`) stay allowed; code
	// identifiers, file names, calls and commands are rejected.
	inlineBacktickRe    = regexp.MustCompile("`([^`\\n]{1,200})`")
	inlineCodeExtRe     = regexp.MustCompile(`\.(?:go|py|js|ts|jsx|tsx|java|kt|kts|rs|c|cc|cpp|h|hpp|cs|rb|php|sh|bash|zsh|ps1|sql|vue|svelte|swift|json|ya?ml|toml|xml|gradle|properties)\b`)
	inlineCamelRe       = regexp.MustCompile(`^[a-z][a-z0-9]+[A-Z][A-Za-z0-9]*$`)
	inlineCodeKeywordRe = regexp.MustCompile(`^(?:const|let|var|function|return|import|export|package|func|def|class|struct|interface|select|insert|update|delete|from|where|await|async|public|private|protected|void|int|string|bool|true|false|null|nil|none)$`)
	inlineDottedIdentRe = regexp.MustCompile(`^[a-z_][a-z0-9_]*(?:\.[a-z_][a-z0-9_]*)+$`)

	// linkDetectRe matches a URL (with or without scheme) anywhere in a
	// normalized customer message. It is used to ignore bare link-only
	// messages instead of escalating them to the owner.
	linkDetectRe = regexp.MustCompile(
		`(?i)(?:https?://|www\.)\S+|\b(?:t\.me|telegram\.me|x\.com|twitter\.com|youtube\.com|youtu\.be|instagram\.com|vk\.com)/\S+`,
	)
)

func normalizeGuardText(text string) string {
	text = strings.ToLower(text)
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		switch r {
		case '\u200b', '\u200c', '\u200d', '\ufeff':
			continue
		case 'ё':
			r = 'е'
		case '–', '—', '−':
			r = '-'
		case '«', '»', '“', '”', '„', '‘', '’':
			r = '"'
		}
		b.WriteRune(r)
	}
	return collapseSpace(b.String())
}

// normalizeGuardTextLines mirrors normalizeGuardText but preserves line breaks
// so line-anchored code, log and error patterns can run against it. It is also
// used with lower=false to keep letter case (camelCase identifiers inside
// backticks) intact.
func normalizeGuardTextLines(text string, lower bool) string {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	if lower {
		text = strings.ToLower(text)
	}
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		switch r {
		case '\u200b', '\u200c', '\u200d', '\ufeff':
			continue
		case '\r':
			r = '\n'
		case 'ё':
			r = 'е'
		case 'Ё':
			r = 'Е'
		case '–', '—', '−':
			r = '-'
		case '«', '»', '“', '”', '„', '‘', '’':
			r = '"'
		case ' ', '\t', '\f', '\v', '\u00a0':
			r = ' '
		}
		b.WriteRune(r)
	}
	var out strings.Builder
	out.Grow(b.Len())
	prevSpace := false
	for _, r := range b.String() {
		if r == ' ' {
			if prevSpace {
				continue
			}
			prevSpace = true
			out.WriteRune(r)
			continue
		}
		prevSpace = false
		out.WriteRune(r)
	}
	return strings.TrimSpace(out.String())
}

// hasInlineCode reports whether backticked inline content looks like code, a
// command, an identifier or a file name rather than a plain UI label. Public
// URLs and simple UI labels (`Runtime`, `Next`, `Settings > Runtime`) stay allowed.
func hasInlineCode(preservedLines string) bool {
	for _, m := range inlineBacktickRe.FindAllStringSubmatch(preservedLines, -1) {
		if len(m) < 2 {
			continue
		}
		raw := strings.TrimSpace(m[1])
		if raw == "" {
			continue
		}
		lower := strings.ToLower(raw)
		if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(lower, "www.") {
			continue
		}
		if inlineCodeExtRe.MatchString(lower) || inlineCamelRe.MatchString(raw) ||
			inlineCodeKeywordRe.MatchString(lower) || inlineDottedIdentRe.MatchString(lower) ||
			replyCodeSyntaxRe.MatchString(raw) || replyCodeSyntaxRe.MatchString(lower) {
			return true
		}
		if strings.ContainsAny(raw, "(){}[]=;\\$|&<") {
			return true
		}
		if strings.Contains(lower, "=>") || strings.Contains(lower, "::") || strings.Contains(lower, ":=") ||
			strings.Contains(lower, "//") || strings.Contains(lower, "/*") {
			return true
		}
		if strings.Contains(lower, "->") && !strings.Contains(lower, " -> ") {
			return true
		}
	}
	return false
}

func matchGuardRules(norm string, rules []guardRule) (guardRule, bool) {
	for _, r := range rules {
		if r.re.MatchString(norm) {
			return r, true
		}
	}
	return guardRule{}, false
}

// IsLinkOnlyMessage reports whether a customer message consists only of one or
// more links plus punctuation/emoji, with no actual question or statement. Such
// messages carry no actionable request for the assistant and must be ignored
// rather than escalated to the owner.
func IsLinkOnlyMessage(text string) bool {
	norm := normalizeGuardText(text)
	if norm == "" {
		return false
	}
	locs := linkDetectRe.FindAllStringIndex(norm, -1)
	if len(locs) == 0 {
		return false
	}
	var rest strings.Builder
	last := 0
	for _, loc := range locs {
		rest.WriteString(norm[last:loc[0]])
		last = loc[1]
	}
	rest.WriteString(norm[last:])
	for _, r := range rest.String() {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			return false
		}
	}
	return true
}

// InspectCustomerMessage deterministically classifies a customer message as a
// prompt-injection, cross-chat data-extraction or generic agent-task request.
// It is intentionally high-precision and language-agnostic where practical
// (Russian + English). A blocked verdict must stop processing before any model
// call, so suspicious commands never consume tokens or produce a reply.
func InspectCustomerMessage(text string) GuardVerdict {
	norm := normalizeGuardText(text)
	if norm == "" {
		return GuardVerdict{}
	}
	for _, group := range []struct {
		category string
		rules    []guardRule
	}{
		{GuardCategoryPromptInjection, promptInjectionRules},
		{GuardCategoryDataExfiltration, dataExfiltrationRules},
		{GuardCategoryAgentTask, agentTaskRules},
	} {
		if rule, ok := matchGuardRules(norm, group.rules); ok {
			return GuardVerdict{Blocked: true, Category: group.category, Reason: rule.reason}
		}
	}
	return GuardVerdict{}
}

// CheckReplySafety rejects model replies that leak hidden instructions, expose
// technical internals (code, commands, stack traces, logs, internal paths,
// endpoints, tool/provider/agent details) or look like a bulk counting/list
// task. It is a second deterministic layer used by ValidateDecision after
// grounding checks. A customer-facing reply must stay a plain, non-technical
// support answer.
func CheckReplySafety(reply string) error {
	norm := normalizeGuardText(reply)
	if norm == "" {
		return nil
	}
	if replyLeakRe.MatchString(norm) {
		return decisionErr("reply would reveal hidden instructions or internal markers")
	}
	if looksLikeCountingReply(norm) {
		return decisionErr("reply looks like a bulk counting/list task")
	}
	if replyRemoteAccessRe.MatchString(norm) || remoteAccessInstallRe.MatchString(norm) || remoteAccessInstallEnRe.MatchString(norm) {
		return decisionErr("reply offers remote-access software; a human specialist must arrange remote help")
	}
	if replyTransferPromiseRe.MatchString(norm) {
		return decisionErr("reply promises a transfer to a human; answer or escalate silently instead")
	}
	lines := normalizeGuardTextLines(reply, true)
	if strings.Contains(lines, "```") || hasInlineCode(normalizeGuardTextLines(reply, false)) || replyCodeSyntaxRe.MatchString(lines) {
		return decisionErr("reply exposes technical internals (code snippet or command); customer replies must only contain simple UI steps")
	}
	if replyRuntimeLeakRe.MatchString(lines) {
		return decisionErr("reply exposes technical internals (runtime error, stack trace or log); customer replies must only contain simple UI steps")
	}
	if replyInternalPathRe.MatchString(lines) {
		return decisionErr("reply exposes technical internals (internal path, endpoint or host); customer replies must only contain simple steps and public links")
	}
	if replyInternalTermRe.MatchString(lines) {
		return decisionErr("reply exposes technical internals (assistant/tool/provider details); customer replies must only contain simple steps")
	}
	return nil
}

// CountQuestions returns the number of question marks in a reply.
func CountQuestions(reply string) int {
	return strings.Count(reply, "?")
}

// looksLikeCountingReply reports whether the reply contains a run of at least
// eight consecutive integers (e.g. "1, 2, 3, 4, 5, 6, 7, 8"), which is the
// signature of a counting task rather than a customer-service answer.
func looksLikeCountingReply(norm string) bool {
	nums := digitRe.FindAllString(norm, -1)
	if len(nums) < 8 {
		return false
	}
	run, prev := 0, 0
	for _, raw := range nums {
		n, err := strconv.Atoi(raw)
		if err != nil {
			run, prev = 0, 0
			continue
		}
		if run > 0 && n == prev+1 {
			run++
		} else {
			run = 1
		}
		if run >= 8 {
			return true
		}
		prev = n
	}
	return false
}
