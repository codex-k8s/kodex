-- +goose Up
SET ROLE control_plane_owner;
SET LOCAL lock_timeout = '5s';

-- Сохраняем тот же профиль создания контента и разрешаем ему ровно одну новую операцию.
-- +goose StatementBegin
DO $inline_comment$
DECLARE
  source text;
  create_allow constant text := $allow$('confluence.page.create','confluence.page.comment.create')$allow$;
  generic_deny constant text := $deny$('confluence.page.update','confluence.page.create','confluence.page.comment.create')$deny$;
BEGIN
  SELECT pg_get_functiondef('control_plane.guard_personal_invocation_credential()'::regprocedure) INTO STRICT source;
  IF (length(source)-length(replace(source,create_allow,'')))/length(create_allow) <> 1
   OR (length(source)-length(replace(source,generic_deny,'')))/length(generic_deny) <> 1 THEN
    RAISE EXCEPTION 'Confluence inline credential guard predecessor changed';
  END IF;
  source := replace(source,create_allow,$allow$('confluence.page.create','confluence.page.comment.create','confluence.page.comment.inline.create')$allow$);
  EXECUTE replace(source,generic_deny,$deny$('confluence.page.update','confluence.page.create','confluence.page.comment.create','confluence.page.comment.inline.create')$deny$);
END $inline_comment$;
-- +goose StatementEnd

RESET ROLE;
