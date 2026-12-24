package main

// normalizeVoiceInput canonicalizes only whole, known read-only queries or explicit clarifications after ASR.
// Unknown inputs (including free-form names, negations and compound commands)
// retain their original bytes; never use phonetic matching to execute actions.
func normalizeVoiceInput(raw string) string {
	switch normalizeCommand(raw) {
	case "включи ради маяк", "включи радиумаяк":
		// Ambiguous "radio" transcription otherwise falls into the broad HA
		// "включи <device>" matcher. Empty radio name asks for clarification
		// without catalog access or playback, even with execute=true.
		return "включи радио"
	case "которые сейчас час", "сколько сейчас времени", "подскажи, который час", "подскажи который час", "скажи, сколько времени", "скажи сколько времени":
		return "который час"
	case "подскажи, какая погода сегодня", "подскажи какая погода сегодня":
		return "погода сегодня"
	case "покажи мои заметки", "список заметок":
		return "покажи заметки"
	case "покажи мои напоминания":
		return "покажи напоминания"
	case "какие планы на сегодня":
		return "календарь на сегодня"
	default:
		return raw
	}
}
