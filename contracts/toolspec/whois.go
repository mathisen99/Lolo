package toolspec

var Whois = Definition{Gateway: true, Minimum: Normal, Operations: []Operation{{"channel", Normal, "Look up a current channel member."}, {"network", Admin, "Look up a nick outside the channel."}}, Name: "irc_whois", Description: "Get public IRC WHOIS details for one exact nick.", Fields: map[string]string{"nick": "One exact IRC nick"}}
