-- Retire the old WeChat chat tables. Nothing writes weixin_chat_sessions or
-- weixin_chat_messages any more: 0002 copied every row into
-- external_chat_sessions / external_chat_messages (keeping its id) and 0003
-- validated the copied natural keys. Before the tables go, every legacy row
-- must still have its external counterpart, so no history is lost.

-- Hold the tables from the check to the drop, as 0002 does for the copy.
LOCK TABLE weixin_chat_sessions, weixin_chat_messages IN ACCESS EXCLUSIVE MODE;
LOCK TABLE external_chat_sessions, external_chat_messages IN SHARE ROW EXCLUSIVE MODE;

DO $$
BEGIN
  IF EXISTS (
    SELECT 1 FROM weixin_chat_sessions AS source
    WHERE NOT EXISTS (SELECT 1 FROM external_chat_sessions AS target WHERE target.id = source.id)
  ) THEN
    RAISE EXCEPTION USING
      ERRCODE = '23514',
      MESSAGE = 'weixin chat session has no external chat session counterpart';
  END IF;

  IF EXISTS (
    SELECT 1 FROM weixin_chat_messages AS source
    WHERE NOT EXISTS (SELECT 1 FROM external_chat_messages AS target WHERE target.id = source.id)
  ) THEN
    RAISE EXCEPTION USING
      ERRCODE = '23514',
      MESSAGE = 'weixin chat message has no external chat message counterpart';
  END IF;
END
$$;

-- Dropping a table drops its indexes; they are named here so the retirement
-- is explicit.
DROP INDEX IF EXISTS weixin_chat_messages_external_idx;
DROP INDEX IF EXISTS weixin_chat_messages_chat_created_idx;
DROP TABLE IF EXISTS weixin_chat_messages;

DROP INDEX IF EXISTS weixin_chat_sessions_binding_user_idx;
DROP INDEX IF EXISTS weixin_chat_sessions_linked_session_idx;
DROP TABLE IF EXISTS weixin_chat_sessions;
