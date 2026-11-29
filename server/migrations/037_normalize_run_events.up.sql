-- Rewrite every stored run event into the canonical protocol.RunEvent
-- contract (server/pkg/protocol/runevent.go), then constrain the kinds.
--
-- Earlier daemons stored their engines' own dialects: Pi message_update and
-- message_end records, the "message_end" and "text_delta" kinds, untyped
-- {"delta"} and {"text"} blocks, tool events keyed by toolCallId, id, or
-- tool_use_id, typed status records, and bare error strings. The rules below
-- decode each row exactly as the server's legacy decoder did and store the
-- canonical payload it decoded to. A row that decoded to nothing keeps its
-- payload, which the server already treated as opaque; its kind becomes
-- "other" unless it is a tool, status, or error row. Rows that are already
-- canonical are left as they are, so the rewrite is idempotent.

-- run_event_string is a JSON string's text, '' for JSON null, and NULL for an
-- absent value or any other JSON type.
CREATE FUNCTION pg_temp.run_event_string(value jsonb) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE jsonb_typeof(value) WHEN 'string' THEN value #>> '{}' WHEN 'null' THEN '' END
$$;

-- run_event_typed reports whether value is absent, JSON null, or of JSON type
-- wanted: the values a typed field decodes from.
CREATE FUNCTION pg_temp.run_event_typed(value jsonb, wanted text) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT value IS NULL OR jsonb_typeof(value) IN ('null', wanted)
$$;

CREATE FUNCTION pg_temp.run_event_is_true(value jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT COALESCE(value = 'true'::jsonb, false)
$$;

-- run_event_string_array reports whether value decodes as a list of strings.
CREATE FUNCTION pg_temp.run_event_string_array(value jsonb) RETURNS boolean
LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
    IF value IS NULL OR jsonb_typeof(value) = 'null' THEN
        RETURN true;
    END IF;
    IF jsonb_typeof(value) <> 'array' THEN
        RETURN false;
    END IF;
    RETURN NOT EXISTS (SELECT 1 FROM jsonb_array_elements(value) AS item WHERE jsonb_typeof(item) NOT IN ('string', 'null'));
END
$$;

-- run_event_strings is the list of strings value decodes to, JSON null
-- elements reading as ''.
CREATE FUNCTION pg_temp.run_event_strings(value jsonb) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
    IF jsonb_typeof(value) IS DISTINCT FROM 'array' THEN
        RETURN '[]'::jsonb;
    END IF;
    RETURN COALESCE((SELECT jsonb_agg(COALESCE(item #>> '{}', '') ORDER BY position)
        FROM jsonb_array_elements(value) WITH ORDINALITY AS element(item, position)), '[]'::jsonb);
END
$$;

-- run_event_decodes reports whether a payload decoded into the legacy
-- decoder's payload struct: JSON null, or an object whose known fields have
-- their decoded types.
CREATE FUNCTION pg_temp.run_event_decodes(p jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT jsonb_typeof(p) = 'null' OR (jsonb_typeof(p) = 'object'
        AND pg_temp.run_event_typed(p->'type', 'string')
        AND pg_temp.run_event_typed(p->'role', 'string')
        AND pg_temp.run_event_typed(p->'callId', 'string')
        AND pg_temp.run_event_typed(p->'toolCallId', 'string')
        AND pg_temp.run_event_typed(p->'id', 'string')
        AND pg_temp.run_event_typed(p->'tool_use_id', 'string')
        AND pg_temp.run_event_typed(p->'name', 'string')
        AND pg_temp.run_event_typed(p->'toolName', 'string')
        AND pg_temp.run_event_typed(p->'phase', 'string')
        AND pg_temp.run_event_typed(p->'subtype', 'string')
        AND pg_temp.run_event_typed(p->'code', 'string')
        AND pg_temp.run_event_string_array(p->'texts')
        AND pg_temp.run_event_string_array(p->'thinkings')
        AND pg_temp.run_event_typed(p->'unsupported', 'array')
        AND pg_temp.run_event_typed(p->'isError', 'boolean')
        AND pg_temp.run_event_typed(p->'is_error', 'boolean')
        AND pg_temp.run_event_typed(p->'partial', 'boolean')
        AND pg_temp.run_event_typed(p->'truncated', 'boolean')
        AND pg_temp.run_event_typed(p->'willRetry', 'boolean')
        AND pg_temp.run_event_typed(p->'aborted', 'boolean')
        AND pg_temp.run_event_typed(p->'truncation', 'object')
        AND pg_temp.run_event_typed(p #> '{truncation,truncated}', 'boolean')
        AND pg_temp.run_event_typed(p->'durationMs', 'number')
        AND pg_temp.run_event_typed(p->'assistantMessageEvent', 'object')
        AND pg_temp.run_event_typed(p #> '{assistantMessageEvent,type}', 'string')
        AND pg_temp.run_event_typed(p #> '{assistantMessageEvent,delta}', 'string'))
$$;

-- run_event_error_text reads an error string or an object's message string.
CREATE FUNCTION pg_temp.run_event_error_text(value jsonb) RETURNS text
LANGUAGE sql IMMUTABLE AS $$
    SELECT CASE jsonb_typeof(value)
        WHEN 'string' THEN value #>> '{}'
        WHEN 'object' THEN CASE WHEN jsonb_typeof(value->'message') = 'string' THEN value->>'message' ELSE '' END
        ELSE '' END
$$;

-- run_event_turn_end builds a canonical TurnEndPayload; an empty
-- unsupported list and an empty error are omitted.
CREATE FUNCTION pg_temp.run_event_turn_end(texts jsonb, thinkings jsonb, unsupported jsonb, error text) RETURNS jsonb
LANGUAGE sql IMMUTABLE AS $$
    SELECT jsonb_build_object('type', 'turn_end', 'texts', texts, 'thinkings', thinkings)
        || CASE WHEN jsonb_typeof(unsupported) = 'array' AND jsonb_array_length(unsupported) > 0
            THEN jsonb_build_object('unsupported', unsupported) ELSE '{}'::jsonb END
        || CASE WHEN COALESCE(error, '') <> '' THEN jsonb_build_object('error', error) ELSE '{}'::jsonb END
$$;

-- run_event_message_turn_end is the turn end of a Pi message_end record's
-- message: an assistant message's text and thinking blocks, in order, with
-- every other block unsupported. It is NULL for any other message.
CREATE FUNCTION pg_temp.run_event_message_turn_end(message jsonb) RETURNS jsonb
LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE
    texts jsonb;
    thinkings jsonb;
    unsupported jsonb;
BEGIN
    IF jsonb_typeof(message) IS DISTINCT FROM 'object'
        OR NOT pg_temp.run_event_typed(message->'role', 'string')
        OR NOT pg_temp.run_event_typed(message->'content', 'array')
        OR NOT pg_temp.run_event_typed(message->'errorMessage', 'string')
        OR message->>'role' IS DISTINCT FROM 'assistant' THEN
        RETURN NULL;
    END IF;
    WITH blocks AS (
        SELECT block, position,
            jsonb_typeof(block) = 'object'
                AND pg_temp.run_event_typed(block->'type', 'string')
                AND pg_temp.run_event_typed(block->'text', 'string')
                AND pg_temp.run_event_typed(block->'thinking', 'string') AS decodes
        FROM jsonb_array_elements(CASE WHEN jsonb_typeof(message->'content') = 'array' THEN message->'content' ELSE '[]'::jsonb END)
            WITH ORDINALITY AS element(block, position)
    ), classified AS (
        SELECT block, position, CASE
            WHEN decodes AND block->>'type' = 'text' AND jsonb_typeof(block->'text') = 'string' THEN 'text'
            WHEN decodes AND block->>'type' = 'thinking' AND jsonb_typeof(block->'thinking') = 'string' THEN 'thinking'
            ELSE 'unsupported' END AS class
        FROM blocks
    )
    SELECT COALESCE(jsonb_agg(block->'text' ORDER BY position) FILTER (WHERE class = 'text'), '[]'::jsonb),
        COALESCE(jsonb_agg(block->'thinking' ORDER BY position) FILTER (WHERE class = 'thinking'), '[]'::jsonb),
        COALESCE(jsonb_agg(block ORDER BY position) FILTER (WHERE class = 'unsupported'), '[]'::jsonb)
    INTO texts, thinkings, unsupported
    FROM classified;
    RETURN pg_temp.run_event_turn_end(texts, thinkings, unsupported, COALESCE(message->>'errorMessage', ''));
END
$$;

-- run_event_result_truncated reports whether a tool result marks its output
-- truncated at result.truncated, result.details.truncated, or
-- result.details.truncation.truncated (protocol.ResultTruncated).
CREATE FUNCTION pg_temp.run_event_result_truncated(result jsonb) RETURNS boolean
LANGUAGE sql IMMUTABLE AS $$
    SELECT COALESCE(jsonb_typeof(result) = 'object'
        AND pg_temp.run_event_typed(result->'truncated', 'boolean')
        AND pg_temp.run_event_typed(result->'details', 'object')
        AND pg_temp.run_event_typed(result #> '{details,truncated}', 'boolean')
        AND pg_temp.run_event_typed(result #> '{details,truncation}', 'object')
        AND pg_temp.run_event_typed(result #> '{details,truncation,truncated}', 'boolean')
        AND (pg_temp.run_event_is_true(result->'truncated')
            OR pg_temp.run_event_is_true(result #> '{details,truncated}')
            OR pg_temp.run_event_is_true(result #> '{details,truncation,truncated}')), false)
$$;

-- normalize_run_event is the canonical kind and payload of a stored event.
CREATE FUNCTION pg_temp.normalize_run_event(stored_kind text, raw jsonb, OUT out_kind text, OUT out_payload jsonb)
LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE
    p jsonb := CASE WHEN jsonb_typeof(raw) = 'object' THEN raw ELSE '{}'::jsonb END;
    decodes boolean := pg_temp.run_event_decodes(raw);
    p_type text := COALESCE(p->>'type', '');
    text_kind text := CASE WHEN stored_kind = 'thinking' THEN 'thinking' ELSE 'message' END;
    value text;
    turn jsonb;
    call_id text;
    tool_name text;
    result jsonb;
    phase text;
    is_error boolean := pg_temp.run_event_is_true(p->'isError') OR pg_temp.run_event_is_true(p->'is_error');
    code text;
BEGIN
    -- A tool, status, or error row the rules cannot read keeps its kind, so a
    -- run with a malformed tool call still shows activity. Any other row they
    -- cannot read becomes an opaque other event.
    out_kind := CASE WHEN stored_kind IN ('tool_start', 'tool_update', 'tool_end', 'status', 'error') THEN stored_kind ELSE 'other' END;
    out_payload := raw;

    IF stored_kind IN ('message', 'thinking', 'message_end', 'text_delta') THEN
        IF NOT decodes THEN
            RETURN;
        END IF;
        IF p_type IN ('delta', 'text_delta', 'thinking_delta') THEN
            value := pg_temp.run_event_string(p->'delta');
            IF value IS NOT NULL THEN
                out_kind := CASE p_type WHEN 'text_delta' THEN 'message' WHEN 'thinking_delta' THEN 'thinking' ELSE text_kind END;
                out_payload := jsonb_build_object('type', 'delta', 'delta', value);
            END IF;
        ELSIF p_type = 'block' THEN
            value := pg_temp.run_event_string(p->'text');
            IF value IS NOT NULL THEN
                out_kind := text_kind;
                out_payload := jsonb_build_object('type', 'block', 'text', value);
            END IF;
        ELSIF p_type = 'turn_end' THEN
            out_kind := 'message';
            out_payload := pg_temp.run_event_turn_end(pg_temp.run_event_strings(p->'texts'), pg_temp.run_event_strings(p->'thinkings'),
                p->'unsupported', pg_temp.run_event_error_text(p->'error'));
        ELSIF p_type = 'message_update' THEN
            -- Pi streaming deltas; every other update (text_start, toolcall
            -- deltas, ...) carried no reply text.
            IF jsonb_typeof(p->'assistantMessageEvent') = 'object'
                AND p #>> '{assistantMessageEvent,type}' IN ('text_delta', 'thinking_delta') THEN
                out_kind := CASE p #>> '{assistantMessageEvent,type}' WHEN 'thinking_delta' THEN 'thinking' ELSE 'message' END;
                out_payload := jsonb_build_object('type', 'delta', 'delta', COALESCE(p #>> '{assistantMessageEvent,delta}', ''));
            END IF;
        ELSIF p_type = 'message_end' OR stored_kind = 'message_end' THEN
            -- Pi turn ends; user and tool result messages carried no reply.
            turn := pg_temp.run_event_message_turn_end(p->'message');
            IF turn IS NOT NULL THEN
                out_kind := 'message';
                out_payload := turn;
            END IF;
        ELSIF COALESCE(p->>'role', '') NOT IN ('', 'assistant') THEN
            NULL;
        ELSIF p_type = '' AND pg_temp.run_event_string(p->'delta') IS NOT NULL THEN
            out_kind := text_kind;
            out_payload := jsonb_build_object('type', 'delta', 'delta', pg_temp.run_event_string(p->'delta'));
        ELSIF p_type = '' AND pg_temp.run_event_string(p->'text') IS NOT NULL THEN
            -- Claude and Codex discrete blocks; the retired text_delta kind
            -- streamed its text.
            value := pg_temp.run_event_string(p->'text');
            IF stored_kind = 'text_delta' THEN
                out_kind := 'message';
                out_payload := jsonb_build_object('type', 'delta', 'delta', value);
            ELSE
                out_kind := text_kind;
                out_payload := jsonb_build_object('type', 'block', 'text', value);
            END IF;
        END IF;

    ELSIF stored_kind IN ('tool_start', 'tool_update', 'tool_end') THEN
        IF NOT decodes THEN
            RETURN;
        END IF;
        call_id := COALESCE(NULLIF(p->>'callId', ''), NULLIF(p->>'toolCallId', ''), NULLIF(p->>'id', ''), NULLIF(p->>'tool_use_id', ''));
        IF call_id IS NULL THEN
            RETURN;
        END IF;
        tool_name := COALESCE(NULLIF(p->>'name', ''), NULLIF(p->>'toolName', ''));
        result := CASE WHEN p ? 'result' THEN p->'result' WHEN p ? 'output' THEN p->'output' END;
        out_kind := stored_kind;
        out_payload := jsonb_build_object('callId', call_id)
            || CASE WHEN tool_name IS NOT NULL THEN jsonb_build_object('name', tool_name) ELSE '{}'::jsonb END
            || CASE WHEN p ? 'args' THEN jsonb_build_object('args', p->'args')
                WHEN p ? 'input' THEN jsonb_build_object('args', p->'input') ELSE '{}'::jsonb END
            || CASE WHEN result IS NOT NULL THEN jsonb_build_object('result', result) ELSE '{}'::jsonb END
            || CASE WHEN is_error THEN '{"isError": true}'::jsonb ELSE '{}'::jsonb END
            || CASE WHEN pg_temp.run_event_is_true(p->'partial') THEN '{"partial": true}'::jsonb ELSE '{}'::jsonb END
            || CASE WHEN pg_temp.run_event_is_true(p->'truncated') OR pg_temp.run_event_is_true(p #> '{truncation,truncated}')
                OR pg_temp.run_event_result_truncated(result) THEN '{"truncated": true}'::jsonb ELSE '{}'::jsonb END
            || CASE WHEN jsonb_typeof(p->'durationMs') = 'number' AND (p->>'durationMs')::numeric >= 0
                THEN jsonb_build_object('durationMs', floor((p->>'durationMs')::numeric)::bigint) ELSE '{}'::jsonb END;

    ELSIF stored_kind = 'status' THEN
        IF NOT decodes THEN
            RETURN;
        END IF;
        phase := COALESCE(p->>'phase', '');
        IF phase = '' THEN
            CASE p_type
                WHEN 'agent_end', 'result', 'turn.completed' THEN
                    phase := 'turn_end';
                WHEN 'turn.failed' THEN
                    phase := 'turn_end';
                    is_error := true;
                WHEN 'agent_settled' THEN
                    phase := 'settled';
                WHEN '' THEN
                    RETURN;
                ELSE
                    phase := p_type;
            END CASE;
        END IF;
        out_kind := 'status';
        out_payload := jsonb_build_object('phase', phase)
            || CASE WHEN COALESCE(p->>'subtype', '') <> '' THEN jsonb_build_object('subtype', p->>'subtype') ELSE '{}'::jsonb END
            || CASE WHEN pg_temp.run_event_is_true(p->'willRetry') THEN '{"willRetry": true}'::jsonb ELSE '{}'::jsonb END
            || CASE WHEN pg_temp.run_event_is_true(p->'aborted') THEN '{"aborted": true}'::jsonb ELSE '{}'::jsonb END
            || CASE WHEN is_error THEN '{"isError": true}'::jsonb ELSE '{}'::jsonb END;

    ELSIF stored_kind = 'error' THEN
        IF jsonb_typeof(raw) IN ('string', 'null') THEN
            value := pg_temp.run_event_string(raw);
            code := '';
        ELSIF decodes THEN
            value := pg_temp.run_event_string(p->'message');
            IF COALESCE(value, '') = '' THEN
                value := pg_temp.run_event_error_text(p->'error');
            END IF;
            code := COALESCE(p->>'code', '');
        END IF;
        IF COALESCE(value, '') <> '' THEN
            out_kind := 'error';
            out_payload := jsonb_build_object('message', value)
                || CASE WHEN code <> '' THEN jsonb_build_object('code', code) ELSE '{}'::jsonb END;
        END IF;
    END IF;
END
$$;

UPDATE run_events AS event
SET kind = normalized.out_kind, payload = normalized.out_payload
FROM (
    SELECT stored.id, n.out_kind, n.out_payload
    FROM run_events AS stored
    CROSS JOIN LATERAL pg_temp.normalize_run_event(stored.kind, stored.payload) AS n
    WHERE n.out_kind IS DISTINCT FROM stored.kind OR n.out_payload IS DISTINCT FROM stored.payload
) AS normalized
WHERE event.id = normalized.id;

DROP FUNCTION pg_temp.normalize_run_event(text, jsonb);
DROP FUNCTION pg_temp.run_event_result_truncated(jsonb);
DROP FUNCTION pg_temp.run_event_message_turn_end(jsonb);
DROP FUNCTION pg_temp.run_event_turn_end(jsonb, jsonb, jsonb, text);
DROP FUNCTION pg_temp.run_event_error_text(jsonb);
DROP FUNCTION pg_temp.run_event_decodes(jsonb);
DROP FUNCTION pg_temp.run_event_strings(jsonb);
DROP FUNCTION pg_temp.run_event_string_array(jsonb);
DROP FUNCTION pg_temp.run_event_is_true(jsonb);
DROP FUNCTION pg_temp.run_event_typed(jsonb, text);
DROP FUNCTION pg_temp.run_event_string(jsonb);

ALTER TABLE run_events ADD CONSTRAINT run_events_kind_check
    CHECK (kind IN ('message', 'thinking', 'tool_start', 'tool_update', 'tool_end', 'status', 'error', 'other'));
