-- Queries compiled by sqlc into gen/db (run weft gen after editing).

-- name: CreateGreeting :one
INSERT INTO greetings (name) VALUES ($1) RETURNING *;

-- name: CountGreetings :one
SELECT count(*) FROM greetings WHERE name = $1;
