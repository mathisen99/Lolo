package toolspec

var Clock = Definition{Gateway: true, Minimum: Normal, Name: "local_time", Description: "Get the actual weekday, date, time, offset and timezone for now.", Fields: map[string]string{"zone": "IANA zone or empty for Europe/Mariehamn"}}
