package store

// An address as the member_email view writes it, by where a member's record has it.
const (
	memberUWKey       = `lower(trim(uw_email, char(9,10,13,32)))`
	memberCSKey       = `lower(trim(json_extract(record_json, '$.cs_email'), char(9,10,13,32)))`
	memberPersonalKey = `lower(trim(json_extract(record_json, '$.personal_email'), char(9,10,13,32)))`
)
