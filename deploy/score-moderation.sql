-- Run in the Score database as its schema owner. Grant the dedicated admin role
-- SELECT on entries and score_moderation_audit, EXECUTE on this function only.
-- Do not grant that role direct DELETE/UPDATE on entries or audit tables.
BEGIN;
CREATE TABLE IF NOT EXISTS public.score_moderation_audit (
 id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
 actor uuid NOT NULL,
 reason text NOT NULL CHECK (length(btrim(reason)) BETWEEN 1 AND 500),
 title_key text NOT NULL,
 board_id text NOT NULL,
 account uuid NOT NULL,
 sub integer NOT NULL,
 score bigint NOT NULL,
 entry_updated timestamptz NOT NULL,
 created_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE OR REPLACE FUNCTION public.admin_delete_score(
 p_actor uuid, p_reason text, p_title text, p_board text,
 p_account uuid, p_sub integer, p_score bigint, p_updated timestamptz
) RETURNS bigint LANGUAGE plpgsql SECURITY DEFINER SET search_path=pg_catalog AS $$
DECLARE audit_id bigint;
BEGIN
 IF length(btrim(p_reason)) NOT BETWEEN 1 AND 500 OR p_reason IS NULL THEN
  RAISE EXCEPTION 'moderation reason required';
 END IF;
 WITH removed AS (
  DELETE FROM public.entries
  WHERE title_key=p_title AND board_id=p_board AND account=p_account
    AND sub=p_sub AND score=p_score AND updated=p_updated
  RETURNING title_key,board_id,account,sub,score,updated
 ) INSERT INTO public.score_moderation_audit(actor,reason,title_key,board_id,account,sub,score,entry_updated)
 SELECT p_actor,btrim(p_reason),title_key,board_id,account,sub,score,updated FROM removed
 RETURNING id INTO audit_id;
 RETURN audit_id;
END $$;
REVOKE ALL ON FUNCTION public.admin_delete_score(uuid,text,text,text,uuid,integer,bigint,timestamptz) FROM PUBLIC;
REVOKE ALL ON public.score_moderation_audit FROM PUBLIC;
COMMIT;
