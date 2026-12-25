-- +goose Up
-- The server used to save a Portuguese default when WhatsApp sent no caption, group name or button label, and
-- when a live location ended. It now saves null, and the UI supplies the text in the user's language.
-- Someone can also write one of these texts, so a value is cleared only if it is not in the original message.
-- Each WHERE skips the rows without a default: rewriting them all could exceed the time that startup allows.

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION pg_temp.invented(value text, defaults text[], raw jsonb) RETURNS boolean
LANGUAGE sql AS $$
  SELECT CASE WHEN value = ANY (defaults)
    THEN position(convert_to(value, 'UTF8') IN decode(coalesce(raw ->> 'proto', ''), 'base64')) = 0
    ELSE false END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION pg_temp.clear_value(doc jsonb, path text[], default_text text, raw jsonb) RETURNS jsonb
LANGUAGE sql AS $$
  SELECT CASE WHEN pg_temp.invented(doc #>> path, ARRAY[default_text], raw) THEN jsonb_set(doc, path, 'null') ELSE doc END
$$;
-- +goose StatementEnd

-- +goose StatementBegin
CREATE OR REPLACE FUNCTION pg_temp.clear_buttons(doc jsonb, path text[], raw jsonb) RETURNS jsonb
LANGUAGE sql AS $$
  SELECT CASE WHEN jsonb_typeof(doc #> path) = 'array' THEN jsonb_set(doc, path, (
    SELECT coalesce(jsonb_agg(
      CASE WHEN pg_temp.invented(button ->> 'text', ARRAY['Ação não suportada', 'Abrir link', 'Ligar'], raw)
        THEN jsonb_set(button, '{text}', 'null') ELSE button END ORDER BY position), '[]')
    FROM jsonb_array_elements(doc #> path) WITH ORDINALITY AS item (button, position)
  )) ELSE doc END
$$;
-- +goose StatementEnd

UPDATE wa_messages
SET text = NULL,
    content = CASE WHEN jsonb_typeof(content -> 'location') = 'object'
      THEN jsonb_set(content, '{location,ended}', 'true') ELSE content END
WHERE type = 'location' AND pg_temp.invented(text, ARRAY['Localização em tempo real encerrada'], raw_content);

UPDATE wa_messages
SET text = NULL
WHERE type = 'group_invite' AND pg_temp.invented(text, ARRAY['Convite para grupo'], raw_content);

UPDATE wa_messages
SET content = pg_temp.clear_value(content, '{groupInvite,name}', 'Grupo do WhatsApp', raw_content)
WHERE type = 'group_invite' AND content #>> '{groupInvite,name}' = 'Grupo do WhatsApp';

UPDATE wa_messages
SET content = pg_temp.clear_buttons(
  pg_temp.clear_value(content, '{interactive,list,buttonText}', 'Ver opções', raw_content),
  '{interactive,buttons}', raw_content)
WHERE content #>> '{interactive,list,buttonText}' = 'Ver opções'
  OR content @? '$.interactive.buttons[*].text ? (@ == "Ação não suportada" || @ == "Abrir link" || @ == "Ligar")';

-- A quote shows only its text. An edited message keeps its first quote but not the original of it, so the
-- check is not possible there.
UPDATE wa_messages
SET content = pg_temp.clear_value(content, '{replyTo,text}', 'Convite para grupo', raw_content)
WHERE content #>> '{replyTo,type}' = 'group_invite' AND content #>> '{replyTo,text}' = 'Convite para grupo'
  AND edited_at IS NULL;

-- +goose Down
-- Nothing to undo: the previous version reads null as a missing text.
SELECT 1;
