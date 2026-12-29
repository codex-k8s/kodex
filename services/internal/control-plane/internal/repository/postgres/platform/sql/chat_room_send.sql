-- name: chat_room_send :exec
INSERT INTO control_plane.chat_room_messages
(ref,organization_id,room_ref,author_id,body,reply_ref,mentions,attachment_set_id,request_key,request_digest)
VALUES ($1,$2::uuid,$3,$4::uuid,$5,NULLIF($6,''),$7,NULLIF($8,'')::uuid,$9,$10)
