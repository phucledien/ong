-- Schema-1 database populated by the M1 binary at commit 6a61f2d: one completed
-- swarm, three failed swarms (ungranted tool, unproduced artifact, provider
-- error) and one queued swarm that never ran. Produced with pg_dump; the
-- schema name fixture_v1 is replaced by the test. Used by TestUpgradeFromV1Data.
--
-- PostgreSQL database dump
--


-- Dumped from database version 18.7 (Debian 18.7-1.pgdg13+5)
-- Dumped by pg_dump version 18.7 (Debian 18.7-1.pgdg13+5)

SET statement_timeout = 0;
SET lock_timeout = 0;
SET idle_in_transaction_session_timeout = 0;
SET transaction_timeout = 0;
SET client_encoding = 'UTF8';
SET standard_conforming_strings = on;
SELECT pg_catalog.set_config('search_path', '', false);
SET check_function_bodies = false;
SET xmloption = content;
SET client_min_messages = warning;
SET row_security = off;

--
-- Name: fixture_v1; Type: SCHEMA; Schema: -; Owner: -
--

CREATE SCHEMA fixture_v1;


--
-- Name: ong_forbid_mutation(); Type: FUNCTION; Schema: fixture_v1; Owner: -
--

CREATE FUNCTION fixture_v1.ong_forbid_mutation() RETURNS trigger
    LANGUAGE plpgsql
    AS $$
BEGIN
  RAISE EXCEPTION '% is append-only', TG_TABLE_NAME;
END
$$;


SET default_tablespace = '';

SET default_table_access_method = heap;

--
-- Name: agent_events; Type: TABLE; Schema: fixture_v1; Owner: -
--

CREATE TABLE fixture_v1.agent_events (
    agent_id text NOT NULL,
    seq bigint NOT NULL,
    event_id text NOT NULL,
    event_type text NOT NULL,
    schema_version integer NOT NULL,
    payload jsonb NOT NULL,
    command_id text,
    causation_id text,
    occurred_at timestamp with time zone NOT NULL,
    recorded_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT agent_events_seq_check CHECK ((seq > 0))
);


--
-- Name: agents; Type: TABLE; Schema: fixture_v1; Owner: -
--

CREATE TABLE fixture_v1.agents (
    id text NOT NULL,
    swarm_id text NOT NULL,
    parent_id text,
    status text NOT NULL,
    version bigint NOT NULL,
    state jsonb NOT NULL,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    CONSTRAINT agents_status_check CHECK ((status = ANY (ARRAY['created'::text, 'ready'::text, 'running'::text, 'waiting_model'::text, 'waiting_tool'::text, 'waiting_children'::text, 'waiting_timer'::text, 'waiting_approval'::text, 'paused'::text, 'completed'::text, 'failed'::text, 'cancelled'::text]))),
    CONSTRAINT agents_version_check CHECK ((version >= 0))
);


--
-- Name: artifacts; Type: TABLE; Schema: fixture_v1; Owner: -
--

CREATE TABLE fixture_v1.artifacts (
    id text NOT NULL,
    swarm_id text NOT NULL,
    sha256 text NOT NULL,
    size_bytes bigint NOT NULL,
    media_type text NOT NULL,
    storage_key text NOT NULL,
    producer_effect_id text,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT artifacts_sha256_check CHECK ((sha256 ~ '^[0-9a-f]{64}$'::text)),
    CONSTRAINT artifacts_size_bytes_check CHECK ((size_bytes >= 0)),
    CONSTRAINT artifacts_storage_key_check CHECK ((storage_key ~ '^sha256/[0-9a-f]{2}/[0-9a-f]{64}$'::text))
);


--
-- Name: commands; Type: TABLE; Schema: fixture_v1; Owner: -
--

CREATE TABLE fixture_v1.commands (
    owner_id text NOT NULL,
    idempotency_key text NOT NULL,
    request_digest text NOT NULL,
    swarm_id text NOT NULL,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT commands_idempotency_key_check CHECK (((length(idempotency_key) >= 1) AND (length(idempotency_key) <= 200)))
);


--
-- Name: effect_attempts; Type: TABLE; Schema: fixture_v1; Owner: -
--

CREATE TABLE fixture_v1.effect_attempts (
    id text NOT NULL,
    effect_id text NOT NULL,
    attempt_no integer NOT NULL,
    worker_id text NOT NULL,
    fence bigint NOT NULL,
    status text NOT NULL,
    started_at timestamp with time zone NOT NULL,
    finished_at timestamp with time zone,
    CONSTRAINT effect_attempts_attempt_no_check CHECK ((attempt_no > 0)),
    CONSTRAINT effect_attempts_status_check CHECK ((status = ANY (ARRAY['started'::text, 'finished'::text])))
);


--
-- Name: effect_intents; Type: TABLE; Schema: fixture_v1; Owner: -
--

CREATE TABLE fixture_v1.effect_intents (
    id text NOT NULL,
    operation_id text NOT NULL,
    swarm_id text NOT NULL,
    agent_id text NOT NULL,
    kind text NOT NULL,
    safety_class text NOT NULL,
    status text NOT NULL,
    request jsonb NOT NULL,
    version bigint NOT NULL,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    CONSTRAINT effect_intents_kind_check CHECK ((kind = ANY (ARRAY['model.invoke'::text, 'tool.invoke'::text]))),
    CONSTRAINT effect_intents_safety_class_check CHECK ((safety_class = ANY (ARRAY['read_only'::text, 'idempotent_write'::text, 'queryable_write'::text, 'non_idempotent_write'::text, 'model'::text]))),
    CONSTRAINT effect_intents_status_check CHECK ((status = ANY (ARRAY['pending'::text, 'dispatch_started'::text, 'succeeded'::text, 'definitely_failed'::text, 'unknown'::text, 'cancelled_before_dispatch'::text]))),
    CONSTRAINT effect_intents_version_check CHECK ((version > 0))
);


--
-- Name: effect_receipts; Type: TABLE; Schema: fixture_v1; Owner: -
--

CREATE TABLE fixture_v1.effect_receipts (
    id text NOT NULL,
    effect_id text NOT NULL,
    attempt_id text NOT NULL,
    outcome text NOT NULL,
    error_code text,
    result jsonb,
    usage jsonb,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT effect_receipts_outcome_check CHECK ((outcome = ANY (ARRAY['succeeded'::text, 'definitely_failed'::text, 'unknown'::text])))
);


--
-- Name: schema_migrations; Type: TABLE; Schema: fixture_v1; Owner: -
--

CREATE TABLE fixture_v1.schema_migrations (
    version integer NOT NULL,
    name text NOT NULL,
    checksum text NOT NULL,
    applied_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL
);


--
-- Name: swarm_events; Type: TABLE; Schema: fixture_v1; Owner: -
--

CREATE TABLE fixture_v1.swarm_events (
    swarm_id text NOT NULL,
    cursor bigint NOT NULL,
    event_type text NOT NULL,
    aggregate_type text NOT NULL,
    aggregate_id text NOT NULL,
    payload jsonb NOT NULL,
    created_at timestamp with time zone NOT NULL,
    CONSTRAINT swarm_events_cursor_check CHECK ((cursor > 0))
);


--
-- Name: swarms; Type: TABLE; Schema: fixture_v1; Owner: -
--

CREATE TABLE fixture_v1.swarms (
    id text NOT NULL,
    owner_id text NOT NULL,
    goal text NOT NULL,
    template text NOT NULL,
    status text NOT NULL,
    version bigint NOT NULL,
    policy jsonb NOT NULL,
    inputs jsonb NOT NULL,
    root_agent_id text NOT NULL,
    event_cursor bigint DEFAULT 0 NOT NULL,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    CONSTRAINT swarms_event_cursor_check CHECK ((event_cursor >= 0)),
    CONSTRAINT swarms_status_check CHECK ((status = ANY (ARRAY['running'::text, 'completed'::text, 'failed'::text]))),
    CONSTRAINT swarms_version_check CHECK ((version > 0))
);


--
-- Name: work_items; Type: TABLE; Schema: fixture_v1; Owner: -
--

CREATE TABLE fixture_v1.work_items (
    id text NOT NULL,
    logical_key text NOT NULL,
    kind text NOT NULL,
    swarm_id text NOT NULL,
    agent_id text,
    effect_id text,
    state text NOT NULL,
    available_at timestamp with time zone NOT NULL,
    priority integer DEFAULT 0 NOT NULL,
    attempts integer DEFAULT 0 NOT NULL,
    lease_owner text,
    lease_until timestamp with time zone,
    fence bigint DEFAULT 0 NOT NULL,
    created_at timestamp with time zone NOT NULL,
    updated_at timestamp with time zone NOT NULL,
    completed_at timestamp with time zone,
    CONSTRAINT work_items_attempts_check CHECK ((attempts >= 0)),
    CONSTRAINT work_items_check CHECK (((state = 'leased'::text) = ((lease_owner IS NOT NULL) AND (lease_until IS NOT NULL)))),
    CONSTRAINT work_items_check1 CHECK (((kind = 'agent.step'::text) = (effect_id IS NULL))),
    CONSTRAINT work_items_fence_check CHECK ((fence >= 0)),
    CONSTRAINT work_items_kind_check CHECK ((kind = ANY (ARRAY['agent.step'::text, 'model.invoke'::text, 'tool.invoke'::text]))),
    CONSTRAINT work_items_state_check CHECK ((state = ANY (ARRAY['ready'::text, 'leased'::text, 'done'::text])))
);


--
-- Data for Name: agent_events; Type: TABLE DATA; Schema: fixture_v1; Owner: -
--

INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 1, 'ev_01a250ae24067ab5946c22b3a40177b2', 'agent.created', 1, '{"goal": "Analyze two sample documents and synthesize findings", "role": "worker", "model": {"model": "scripted-v1", "fixture": "scripted-single", "provider": "scripted"}, "grants": ["text.transform"], "limits": {"max_steps": 20}, "swarm_id": "sw_01a250ae240075ef920da7a08fd3a079"}', 'cli-0abc8f8e636dfca6fde28badaa0dd423', NULL, '2026-12-07 13:25:19.488443+00', '2026-12-07 13:25:19.496813+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 2, 'ev_01a250ae24067bc8a879484eb43a130d', 'agent.scheduled', 1, '{}', 'cli-0abc8f8e636dfca6fde28badaa0dd423', NULL, '2026-12-07 13:25:19.488443+00', '2026-12-07 13:25:19.497713+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 3, 'ev_01a250ae246479b0a39d57549777f91b', 'agent.activated', 1, '{"fence": 1, "work_item_id": "wi_01a250ae240a7960bf74da9c17490255"}', 'wi_01a250ae240a7960bf74da9c17490255', 'wi_01a250ae240a7960bf74da9c17490255', '2026-12-07 13:25:19.588479+00', '2026-12-07 13:25:19.591014+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 4, 'ev_01a250ae246c7bd78dd71b4e219e6c78', 'model.requested', 1, '{"turn": 1, "effect_id": "ef_01a250ae246c7ff293d5ab9c8193c3dd", "operation_id": "ag_01a250ae24027f76a98ce200da8356bd:model:1"}', 'wi_01a250ae240a7960bf74da9c17490255', NULL, '2026-12-07 13:25:19.596049+00', '2026-12-07 13:25:19.596901+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 5, 'ev_01a250ae25687904bcc74b007e468130', 'model.completed', 1, '{"outcome": "succeeded", "effect_id": "ef_01a250ae246c7ff293d5ab9c8193c3dd", "receipt_id": "rc_01a250ae256677ebb8cb074a27596454"}', 'wi_01a250ae246e7d7b877e79c24bc2cf51', 'rc_01a250ae256677ebb8cb074a27596454', '2026-12-07 13:25:19.846357+00', '2026-12-07 13:25:19.849368+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 6, 'ev_01a250ae257172779ec0e334c5ac4752', 'agent.activated', 1, '{"fence": 1, "work_item_id": "wi_01a250ae256a73f0b3ed081a30a6b6a0"}', 'wi_01a250ae256a73f0b3ed081a30a6b6a0', 'wi_01a250ae256a73f0b3ed081a30a6b6a0', '2026-12-07 13:25:19.857547+00', '2026-12-07 13:25:19.858959+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 7, 'ev_01a250ae257671e1abd8ed7fc1aa545a', 'tool.requested', 1, '{"tool": "text.transform", "effect_id": "ef_01a250ae257674a1840bb22c62d4a7e2", "operation_id": "ag_01a250ae24027f76a98ce200da8356bd:tool:1"}', 'wi_01a250ae256a73f0b3ed081a30a6b6a0', 'rc_01a250ae256677ebb8cb074a27596454', '2026-12-07 13:25:19.862793+00', '2026-12-07 13:25:19.863286+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 8, 'ev_01a250ae266a7aaaaeace27d8811abd0', 'tool.completed', 1, '{"outcome": "succeeded", "effect_id": "ef_01a250ae257674a1840bb22c62d4a7e2", "receipt_id": "rc_01a250ae266675069b265c4bfdc04069", "artifact_ids": ["ar_01a250ae26637b88bafa54a0fff5e2cc"]}', 'wi_01a250ae25787b77b15a83370cc23279', 'rc_01a250ae266675069b265c4bfdc04069', '2026-12-07 13:25:20.099451+00', '2026-12-07 13:25:20.10834+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 9, 'ev_01a250ae2678710bb205d8deb3ffc26e', 'agent.activated', 1, '{"fence": 1, "work_item_id": "wi_01a250ae266d7281b49a01a0f4162435"}', 'wi_01a250ae266d7281b49a01a0f4162435', 'wi_01a250ae266d7281b49a01a0f4162435', '2026-12-07 13:25:20.120474+00', '2026-12-07 13:25:20.121482+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 10, 'ev_01a250ae267d79c28a48ee6e97bf9da0', 'model.requested', 1, '{"turn": 2, "effect_id": "ef_01a250ae267d7eae8580defa4d07e0e5", "operation_id": "ag_01a250ae24027f76a98ce200da8356bd:model:2"}', 'wi_01a250ae266d7281b49a01a0f4162435', 'rc_01a250ae266675069b265c4bfdc04069', '2026-12-07 13:25:20.125045+00', '2026-12-07 13:25:20.125974+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 11, 'ev_01a250ae2772729cb88d806f7c577a2a', 'model.completed', 1, '{"outcome": "succeeded", "effect_id": "ef_01a250ae267d7eae8580defa4d07e0e5", "receipt_id": "rc_01a250ae27717f45a0518aef58102c99"}', 'wi_01a250ae267f7db0852fc3a7e4c55d66', 'rc_01a250ae27717f45a0518aef58102c99', '2026-12-07 13:25:20.369207+00', '2026-12-07 13:25:20.371843+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 12, 'ev_01a250ae277f762a895424403b1f5be4', 'agent.activated', 1, '{"fence": 1, "work_item_id": "wi_01a250ae27747c88966938fea39434d2"}', 'wi_01a250ae27747c88966938fea39434d2', 'wi_01a250ae27747c88966938fea39434d2', '2026-12-07 13:25:20.383748+00', '2026-12-07 13:25:20.384489+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 13, 'ev_01a250ae2784717d95532be004147802', 'agent.completed', 1, '{"summary": "Upper-cased the goal with text.transform.", "result_ref": "ar_01a250ae26637b88bafa54a0fff5e2cc"}', 'wi_01a250ae27747c88966938fea39434d2', 'rc_01a250ae27717f45a0518aef58102c99', '2026-12-07 13:25:20.388532+00', '2026-12-07 13:25:20.389374+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae281976cb8aa39fdf89f16c20', 1, 'ev_01a250ae281a777bb7072f1226a3555a', 'agent.created', 1, '{"goal": "fixture ungranted-tool", "role": "worker", "model": {"model": "scripted-v1", "fixture": "ungranted-tool", "provider": "scripted"}, "grants": ["text.transform"], "limits": {"max_steps": 20}, "swarm_id": "sw_01a250ae28197065a54eef69baca72b0"}', 'cli-9fdc0e2ee3cc2d38638af25f7382e566', NULL, '2026-12-07 13:25:20.537491+00', '2026-12-07 13:25:20.538809+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae281976cb8aa39fdf89f16c20', 2, 'ev_01a250ae281a75b0a26a44679a620636', 'agent.scheduled', 1, '{}', 'cli-9fdc0e2ee3cc2d38638af25f7382e566', NULL, '2026-12-07 13:25:20.537491+00', '2026-12-07 13:25:20.539194+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28327139a7c301d81f75ecea', 1, 'ev_01a250ae2833775eae325d1ad0493835', 'agent.created', 1, '{"goal": "fixture unproduced-artifact", "role": "worker", "model": {"model": "scripted-v1", "fixture": "unproduced-artifact", "provider": "scripted"}, "grants": ["text.transform"], "limits": {"max_steps": 20}, "swarm_id": "sw_01a250ae28327a38a1db51318deb18b7"}', 'cli-ca6cf06f7baf4710d7b602145ef2b76e', NULL, '2026-12-07 13:25:20.56244+00', '2026-12-07 13:25:20.564386+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28327139a7c301d81f75ecea', 2, 'ev_01a250ae28337f208cbf863181e1298b', 'agent.scheduled', 1, '{}', 'cli-ca6cf06f7baf4710d7b602145ef2b76e', NULL, '2026-12-07 13:25:20.56244+00', '2026-12-07 13:25:20.565059+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28457cbda047c7e3ef8994ad', 1, 'ev_01a250ae28467b4f8dd28e8e756bdabe', 'agent.created', 1, '{"goal": "fixture provider-error", "role": "worker", "model": {"model": "scripted-v1", "fixture": "provider-error", "provider": "scripted"}, "grants": ["text.transform"], "limits": {"max_steps": 20}, "swarm_id": "sw_01a250ae284478bd803a9aca8de899b7"}', 'cli-b1a31a2c07441a83fedf620d683f3d74', NULL, '2026-12-07 13:25:20.580926+00', '2026-12-07 13:25:20.58276+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28457cbda047c7e3ef8994ad', 2, 'ev_01a250ae28467f618543811649f473c6', 'agent.scheduled', 1, '{}', 'cli-b1a31a2c07441a83fedf620d683f3d74', NULL, '2026-12-07 13:25:20.580926+00', '2026-12-07 13:25:20.583217+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae281976cb8aa39fdf89f16c20', 3, 'ev_01a250ae288c73df95a84f07e4fa2652', 'agent.activated', 1, '{"fence": 1, "work_item_id": "wi_01a250ae281b73a5a5cde6e41bd8563f"}', 'wi_01a250ae281b73a5a5cde6e41bd8563f', 'wi_01a250ae281b73a5a5cde6e41bd8563f', '2026-12-07 13:25:20.652139+00', '2026-12-07 13:25:20.652962+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28457cbda047c7e3ef8994ad', 3, 'ev_01a250ae288c7f62b9c9e7aa35e103e6', 'agent.activated', 1, '{"fence": 1, "work_item_id": "wi_01a250ae28477e8fa93da5e9e0cba462"}', 'wi_01a250ae28477e8fa93da5e9e0cba462', 'wi_01a250ae28477e8fa93da5e9e0cba462', '2026-12-07 13:25:20.65284+00', '2026-12-07 13:25:20.653559+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28327139a7c301d81f75ecea', 3, 'ev_01a250ae288e77cf88c0bd432856248c', 'agent.activated', 1, '{"fence": 1, "work_item_id": "wi_01a250ae28357b5ca76dc8eac9c8458c"}', 'wi_01a250ae28357b5ca76dc8eac9c8458c', 'wi_01a250ae28357b5ca76dc8eac9c8458c', '2026-12-07 13:25:20.654032+00', '2026-12-07 13:25:20.657459+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae281976cb8aa39fdf89f16c20', 4, 'ev_01a250ae289275a8be701898161f1a98', 'model.requested', 1, '{"turn": 1, "effect_id": "ef_01a250ae28927a5ebbb7881ca7681009", "operation_id": "ag_01a250ae281976cb8aa39fdf89f16c20:model:1"}', 'wi_01a250ae281b73a5a5cde6e41bd8563f', NULL, '2026-12-07 13:25:20.65853+00', '2026-12-07 13:25:20.659742+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28457cbda047c7e3ef8994ad', 4, 'ev_01a250ae289370edb2e0c5343941153f', 'model.requested', 1, '{"turn": 1, "effect_id": "ef_01a250ae2893797da366d98b3daa876e", "operation_id": "ag_01a250ae28457cbda047c7e3ef8994ad:model:1"}', 'wi_01a250ae28477e8fa93da5e9e0cba462', NULL, '2026-12-07 13:25:20.659845+00', '2026-12-07 13:25:20.660775+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae281976cb8aa39fdf89f16c20', 5, 'ev_01a250ae297c789e839fb30ca3b29378', 'model.completed', 1, '{"outcome": "succeeded", "effect_id": "ef_01a250ae28927a5ebbb7881ca7681009", "receipt_id": "rc_01a250ae297a7cfeab9f336d171a03d2"}', 'wi_01a250ae28957ea4961946a9fee59d8d', 'rc_01a250ae297a7cfeab9f336d171a03d2', '2026-12-07 13:25:20.890385+00', '2026-12-07 13:25:20.893469+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28457cbda047c7e3ef8994ad', 6, 'ev_01a250ae299b7f3e9fcbfaad7671ef05', 'agent.activated', 1, '{"fence": 1, "work_item_id": "wi_01a250ae297f7d57a65e32e3ec3cddf8"}', 'wi_01a250ae297f7d57a65e32e3ec3cddf8', 'wi_01a250ae297f7d57a65e32e3ec3cddf8', '2026-12-07 13:25:20.923838+00', '2026-12-07 13:25:20.925882+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28457cbda047c7e3ef8994ad', 7, 'ev_01a250ae29a37f3382729c005583cfe1', 'agent.failed', 1, '{"code": "model_failed", "message": "model effect ef_01a250ae2893797da366d98b3daa876e: definitely_failed"}', 'wi_01a250ae297f7d57a65e32e3ec3cddf8', NULL, '2026-12-07 13:25:20.931649+00', '2026-12-07 13:25:20.93437+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28327139a7c301d81f75ecea', 4, 'ev_01a250ae2897742a86c060a0f8d172e1', 'model.requested', 1, '{"turn": 1, "effect_id": "ef_01a250ae289774e78b972014b71bb323", "operation_id": "ag_01a250ae28327139a7c301d81f75ecea:model:1"}', 'wi_01a250ae28357b5ca76dc8eac9c8458c', NULL, '2026-12-07 13:25:20.663006+00', '2026-12-07 13:25:20.664006+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28327139a7c301d81f75ecea', 5, 'ev_01a250ae297e7348bd6a35cf892d1f12', 'model.completed', 1, '{"outcome": "succeeded", "effect_id": "ef_01a250ae289774e78b972014b71bb323", "receipt_id": "rc_01a250ae297b7e7f8faff7c795f9642f"}', 'wi_01a250ae28997e0e90d17d186e71d015', 'rc_01a250ae297b7e7f8faff7c795f9642f', '2026-12-07 13:25:20.891989+00', '2026-12-07 13:25:20.894954+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28327139a7c301d81f75ecea', 6, 'ev_01a250ae299b70b2aab7723b72ce8ff1', 'agent.activated', 1, '{"fence": 1, "work_item_id": "wi_01a250ae297f7c3eb17a3a993185537b"}', 'wi_01a250ae297f7c3eb17a3a993185537b', 'wi_01a250ae297f7c3eb17a3a993185537b', '2026-12-07 13:25:20.923821+00', '2026-12-07 13:25:20.925808+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28327139a7c301d81f75ecea', 7, 'ev_01a250ae29a676988ec1aab1aaff159f', 'agent.failed', 1, '{"code": "output_contract_violation", "message": "artifact \"ar_made_up\" was not produced by this agent"}', 'wi_01a250ae297f7c3eb17a3a993185537b', NULL, '2026-12-07 13:25:20.934486+00', '2026-12-07 13:25:20.935982+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae28457cbda047c7e3ef8994ad', 5, 'ev_01a250ae297d777aaf2f04360272c6e8', 'model.completed', 1, '{"outcome": "definitely_failed", "effect_id": "ef_01a250ae2893797da366d98b3daa876e", "receipt_id": "rc_01a250ae297b727cbdd88f274d64396d"}', 'wi_01a250ae289673f8b20c9251462632b4', 'rc_01a250ae297b727cbdd88f274d64396d', '2026-12-07 13:25:20.891746+00', '2026-12-07 13:25:20.894591+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae281976cb8aa39fdf89f16c20', 6, 'ev_01a250ae299b7e11ba41b3cb74d13725', 'agent.activated', 1, '{"fence": 1, "work_item_id": "wi_01a250ae297e778293f7e5a4c4f36c15"}', 'wi_01a250ae297e778293f7e5a4c4f36c15', 'wi_01a250ae297e778293f7e5a4c4f36c15', '2026-12-07 13:25:20.923822+00', '2026-12-07 13:25:20.925243+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae281976cb8aa39fdf89f16c20', 7, 'ev_01a250ae29a37942b5eca95dd3e42191', 'agent.failed', 1, '{"code": "policy_denied", "message": "tool \"artifact.delete\" is not granted"}', 'wi_01a250ae297e778293f7e5a4c4f36c15', NULL, '2026-12-07 13:25:20.931027+00', '2026-12-07 13:25:20.933873+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae355b71e89f4c72222d919705', 1, 'ev_01a250ae355f7491be373a00adac451e', 'agent.created', 1, '{"goal": "queued, never run", "role": "worker", "model": {"model": "scripted-v1", "fixture": "scripted-single", "provider": "scripted"}, "grants": ["text.transform"], "limits": {"max_steps": 20}, "swarm_id": "sw_01a250ae35597e98a437b5b4ec0256d9"}', 'cli-7ecdc18c289a8ad378c630bab928b45d', NULL, '2026-12-07 13:25:23.929955+00', '2026-12-07 13:25:23.937979+00');
INSERT INTO fixture_v1.agent_events VALUES ('ag_01a250ae355b71e89f4c72222d919705', 2, 'ev_01a250ae355f77c7a163fd6fca6ef451', 'agent.scheduled', 1, '{}', 'cli-7ecdc18c289a8ad378c630bab928b45d', NULL, '2026-12-07 13:25:23.929955+00', '2026-12-07 13:25:23.939303+00');


--
-- Data for Name: agents; Type: TABLE DATA; Schema: fixture_v1; Owner: -
--

INSERT INTO fixture_v1.agents VALUES ('ag_01a250ae24027f76a98ce200da8356bd', 'sw_01a250ae240075ef920da7a08fd3a079', NULL, 'completed', 13, '{"id": "ag_01a250ae24027f76a98ce200da8356bd", "goal": "Analyze two sample documents and synthesize findings", "role": "worker", "model": {"model": "scripted-v1", "fixture": "scripted-single", "provider": "scripted"}, "steps": 4, "grants": ["text.transform"], "limits": {"max_steps": 20}, "status": "completed", "history": [{"kind": "model", "effect_id": "ef_01a250ae246c7ff293d5ab9c8193c3dd", "receipt_id": "rc_01a250ae256677ebb8cb074a27596454"}, {"kind": "tool", "effect_id": "ef_01a250ae257674a1840bb22c62d4a7e2", "receipt_id": "rc_01a250ae266675069b265c4bfdc04069"}, {"kind": "model", "effect_id": "ef_01a250ae267d7eae8580defa4d07e0e5", "receipt_id": "rc_01a250ae27717f45a0518aef58102c99"}], "version": 13, "swarm_id": "sw_01a250ae240075ef920da7a08fd3a079", "artifacts": ["ar_01a250ae26637b88bafa54a0fff5e2cc"], "created_at": "2026-12-07T13:25:19.488443Z", "result_ref": "ar_01a250ae26637b88bafa54a0fff5e2cc", "tool_calls": 1, "updated_at": "2026-12-07T13:25:20.388532Z", "model_turns": 2, "result_summary": "Upper-cased the goal with text.transform."}', '2026-12-07 13:25:19.488443+00', '2026-12-07 13:25:20.388532+00');
INSERT INTO fixture_v1.agents VALUES ('ag_01a250ae281976cb8aa39fdf89f16c20', 'sw_01a250ae28197065a54eef69baca72b0', NULL, 'failed', 7, '{"id": "ag_01a250ae281976cb8aa39fdf89f16c20", "goal": "fixture ungranted-tool", "role": "worker", "model": {"model": "scripted-v1", "fixture": "ungranted-tool", "provider": "scripted"}, "steps": 2, "grants": ["text.transform"], "limits": {"max_steps": 20}, "status": "failed", "history": [{"kind": "model", "effect_id": "ef_01a250ae28927a5ebbb7881ca7681009", "receipt_id": "rc_01a250ae297a7cfeab9f336d171a03d2"}], "version": 7, "swarm_id": "sw_01a250ae28197065a54eef69baca72b0", "created_at": "2026-12-07T13:25:20.537491Z", "tool_calls": 0, "updated_at": "2026-12-07T13:25:20.931027Z", "model_turns": 1, "failure_code": "policy_denied", "failure_message": "tool \"artifact.delete\" is not granted"}', '2026-12-07 13:25:20.537491+00', '2026-12-07 13:25:20.931027+00');
INSERT INTO fixture_v1.agents VALUES ('ag_01a250ae28457cbda047c7e3ef8994ad', 'sw_01a250ae284478bd803a9aca8de899b7', NULL, 'failed', 7, '{"id": "ag_01a250ae28457cbda047c7e3ef8994ad", "goal": "fixture provider-error", "role": "worker", "model": {"model": "scripted-v1", "fixture": "provider-error", "provider": "scripted"}, "steps": 2, "grants": ["text.transform"], "limits": {"max_steps": 20}, "status": "failed", "history": [{"kind": "model", "effect_id": "ef_01a250ae2893797da366d98b3daa876e", "receipt_id": "rc_01a250ae297b727cbdd88f274d64396d"}], "version": 7, "swarm_id": "sw_01a250ae284478bd803a9aca8de899b7", "created_at": "2026-12-07T13:25:20.580926Z", "tool_calls": 0, "updated_at": "2026-12-07T13:25:20.931649Z", "model_turns": 1, "failure_code": "model_failed", "failure_message": "model effect ef_01a250ae2893797da366d98b3daa876e: definitely_failed"}', '2026-12-07 13:25:20.580926+00', '2026-12-07 13:25:20.931649+00');
INSERT INTO fixture_v1.agents VALUES ('ag_01a250ae28327139a7c301d81f75ecea', 'sw_01a250ae28327a38a1db51318deb18b7', NULL, 'failed', 7, '{"id": "ag_01a250ae28327139a7c301d81f75ecea", "goal": "fixture unproduced-artifact", "role": "worker", "model": {"model": "scripted-v1", "fixture": "unproduced-artifact", "provider": "scripted"}, "steps": 2, "grants": ["text.transform"], "limits": {"max_steps": 20}, "status": "failed", "history": [{"kind": "model", "effect_id": "ef_01a250ae289774e78b972014b71bb323", "receipt_id": "rc_01a250ae297b7e7f8faff7c795f9642f"}], "version": 7, "swarm_id": "sw_01a250ae28327a38a1db51318deb18b7", "created_at": "2026-12-07T13:25:20.56244Z", "tool_calls": 0, "updated_at": "2026-12-07T13:25:20.934486Z", "model_turns": 1, "failure_code": "output_contract_violation", "failure_message": "artifact \"ar_made_up\" was not produced by this agent"}', '2026-12-07 13:25:20.56244+00', '2026-12-07 13:25:20.934486+00');
INSERT INTO fixture_v1.agents VALUES ('ag_01a250ae355b71e89f4c72222d919705', 'sw_01a250ae35597e98a437b5b4ec0256d9', NULL, 'ready', 2, '{"id": "ag_01a250ae355b71e89f4c72222d919705", "goal": "queued, never run", "role": "worker", "model": {"model": "scripted-v1", "fixture": "scripted-single", "provider": "scripted"}, "steps": 0, "grants": ["text.transform"], "limits": {"max_steps": 20}, "status": "ready", "version": 2, "swarm_id": "sw_01a250ae35597e98a437b5b4ec0256d9", "created_at": "2026-12-07T13:25:23.929955Z", "tool_calls": 0, "updated_at": "2026-12-07T13:25:23.929955Z", "model_turns": 0}', '2026-12-07 13:25:23.929955+00', '2026-12-07 13:25:23.929955+00');


--
-- Data for Name: artifacts; Type: TABLE DATA; Schema: fixture_v1; Owner: -
--

INSERT INTO fixture_v1.artifacts VALUES ('ar_01a250ae26637b88bafa54a0fff5e2cc', 'sw_01a250ae240075ef920da7a08fd3a079', 'f6234923e349a6b4977e7096e3ff24914022d0785d39e0f91622d0d7627c973e', 52, 'text/plain; charset=utf-8', 'sha256/f6/f6234923e349a6b4977e7096e3ff24914022d0785d39e0f91622d0d7627c973e', 'ef_01a250ae257674a1840bb22c62d4a7e2', '2026-12-07 13:25:20.099451+00');


--
-- Data for Name: commands; Type: TABLE DATA; Schema: fixture_v1; Owner: -
--

INSERT INTO fixture_v1.commands VALUES ('local', 'cli-0abc8f8e636dfca6fde28badaa0dd423', 'cbafa48e3db77490808a522e866815ec373ecba484efa00e7b4d158db476beec', 'sw_01a250ae240075ef920da7a08fd3a079', '2026-12-07 13:25:19.489448+00');
INSERT INTO fixture_v1.commands VALUES ('local', 'cli-9fdc0e2ee3cc2d38638af25f7382e566', '12741341bb1e2bae3fe3999f8e3005cd9db0ad00f73ae84f5d9c6cc59e7f73eb', 'sw_01a250ae28197065a54eef69baca72b0', '2026-12-07 13:25:20.537602+00');
INSERT INTO fixture_v1.commands VALUES ('local', 'cli-ca6cf06f7baf4710d7b602145ef2b76e', 'ed5ae2a31615070227e332e0a0f8d20b4c6e23454fd2125f9b8ecf81230c1c8f', 'sw_01a250ae28327a38a1db51318deb18b7', '2026-12-07 13:25:20.562524+00');
INSERT INTO fixture_v1.commands VALUES ('local', 'cli-b1a31a2c07441a83fedf620d683f3d74', '783362424fac544ab116e91eb4ac2f88098cbd981eaee71bf4b5fbc05e96389f', 'sw_01a250ae284478bd803a9aca8de899b7', '2026-12-07 13:25:20.580959+00');
INSERT INTO fixture_v1.commands VALUES ('local', 'cli-7ecdc18c289a8ad378c630bab928b45d', '69bdceda8380eff7e5e36ef9c77ae44f6af7fd9a98b32a604df2b4d2c67d837f', 'sw_01a250ae35597e98a437b5b4ec0256d9', '2026-12-07 13:25:23.931019+00');


--
-- Data for Name: effect_attempts; Type: TABLE DATA; Schema: fixture_v1; Owner: -
--

INSERT INTO fixture_v1.effect_attempts VALUES ('at_01a250ae255f7c4babe73009e0f29f89', 'ef_01a250ae246c7ff293d5ab9c8193c3dd', 1, 'fixture-host/36249/wk_01a250ae235474c38afa4b396cf9b7ad', 1, 'finished', '2026-12-07 13:25:19.839443+00', '2026-12-07 13:25:19.846357+00');
INSERT INTO fixture_v1.effect_attempts VALUES ('at_01a250ae26557f02998411e6359ba78e', 'ef_01a250ae257674a1840bb22c62d4a7e2', 1, 'fixture-host/36249/wk_01a250ae235474c38afa4b396cf9b7ad', 1, 'finished', '2026-12-07 13:25:20.085392+00', '2026-12-07 13:25:20.099451+00');
INSERT INTO fixture_v1.effect_attempts VALUES ('at_01a250ae276a7e0e88e4bfa55f9c8ba7', 'ef_01a250ae267d7eae8580defa4d07e0e5', 1, 'fixture-host/36249/wk_01a250ae235474c38afa4b396cf9b7ad', 1, 'finished', '2026-12-07 13:25:20.362138+00', '2026-12-07 13:25:20.369207+00');
INSERT INTO fixture_v1.effect_attempts VALUES ('at_01a250ae297570919d6eda317faca64e', 'ef_01a250ae28927a5ebbb7881ca7681009', 1, 'fixture-host/36249/wk_01a250ae235474c38afa4b396cf9b7ad', 1, 'finished', '2026-12-07 13:25:20.885795+00', '2026-12-07 13:25:20.890385+00');
INSERT INTO fixture_v1.effect_attempts VALUES ('at_01a250ae29767cf69a7a88e0b085e211', 'ef_01a250ae2893797da366d98b3daa876e', 1, 'fixture-host/36249/wk_01a250ae235474c38afa4b396cf9b7ad', 1, 'finished', '2026-12-07 13:25:20.886043+00', '2026-12-07 13:25:20.891746+00');
INSERT INTO fixture_v1.effect_attempts VALUES ('at_01a250ae297670c4b0a6766875a89265', 'ef_01a250ae289774e78b972014b71bb323', 1, 'fixture-host/36249/wk_01a250ae235474c38afa4b396cf9b7ad', 1, 'finished', '2026-12-07 13:25:20.886557+00', '2026-12-07 13:25:20.891989+00');


--
-- Data for Name: effect_intents; Type: TABLE DATA; Schema: fixture_v1; Owner: -
--

INSERT INTO fixture_v1.effect_intents VALUES ('ef_01a250ae246c7ff293d5ab9c8193c3dd', 'ag_01a250ae24027f76a98ce200da8356bd:model:1', 'sw_01a250ae240075ef920da7a08fd3a079', 'ag_01a250ae24027f76a98ce200da8356bd', 'model.invoke', 'model', 'succeeded', '{"turn": 1}', 3, '2026-12-07 13:25:19.596049+00', '2026-12-07 13:25:19.846357+00');
INSERT INTO fixture_v1.effect_intents VALUES ('ef_01a250ae257674a1840bb22c62d4a7e2', 'ag_01a250ae24027f76a98ce200da8356bd:tool:1', 'sw_01a250ae240075ef920da7a08fd3a079', 'ag_01a250ae24027f76a98ce200da8356bd', 'tool.invoke', 'idempotent_write', 'succeeded', '{"tool": "text.transform", "arguments": {"op": "uppercase", "text": "Analyze two sample documents and synthesize findings"}}', 3, '2026-12-07 13:25:19.862793+00', '2026-12-07 13:25:20.099451+00');
INSERT INTO fixture_v1.effect_intents VALUES ('ef_01a250ae267d7eae8580defa4d07e0e5', 'ag_01a250ae24027f76a98ce200da8356bd:model:2', 'sw_01a250ae240075ef920da7a08fd3a079', 'ag_01a250ae24027f76a98ce200da8356bd', 'model.invoke', 'model', 'succeeded', '{"turn": 2}', 3, '2026-12-07 13:25:20.125045+00', '2026-12-07 13:25:20.369207+00');
INSERT INTO fixture_v1.effect_intents VALUES ('ef_01a250ae28927a5ebbb7881ca7681009', 'ag_01a250ae281976cb8aa39fdf89f16c20:model:1', 'sw_01a250ae28197065a54eef69baca72b0', 'ag_01a250ae281976cb8aa39fdf89f16c20', 'model.invoke', 'model', 'succeeded', '{"turn": 1}', 3, '2026-12-07 13:25:20.65853+00', '2026-12-07 13:25:20.890385+00');
INSERT INTO fixture_v1.effect_intents VALUES ('ef_01a250ae2893797da366d98b3daa876e', 'ag_01a250ae28457cbda047c7e3ef8994ad:model:1', 'sw_01a250ae284478bd803a9aca8de899b7', 'ag_01a250ae28457cbda047c7e3ef8994ad', 'model.invoke', 'model', 'definitely_failed', '{"turn": 1}', 3, '2026-12-07 13:25:20.659845+00', '2026-12-07 13:25:20.891746+00');
INSERT INTO fixture_v1.effect_intents VALUES ('ef_01a250ae289774e78b972014b71bb323', 'ag_01a250ae28327139a7c301d81f75ecea:model:1', 'sw_01a250ae28327a38a1db51318deb18b7', 'ag_01a250ae28327139a7c301d81f75ecea', 'model.invoke', 'model', 'succeeded', '{"turn": 1}', 3, '2026-12-07 13:25:20.663006+00', '2026-12-07 13:25:20.891989+00');


--
-- Data for Name: effect_receipts; Type: TABLE DATA; Schema: fixture_v1; Owner: -
--

INSERT INTO fixture_v1.effect_receipts VALUES ('rc_01a250ae256677ebb8cb074a27596454', 'ef_01a250ae246c7ff293d5ab9c8193c3dd', 'at_01a250ae255f7c4babe73009e0f29f89', 'succeeded', NULL, '{"tool": "text.transform", "action": "tool_call", "arguments": {"op": "uppercase", "text": "Analyze two sample documents and synthesize findings"}}', '{"model": "scripted-v1", "provider": "scripted", "input_tokens": 120, "output_tokens": 24, "provider_request_id": "scripted:ag_01a250ae24027f76a98ce200da8356bd:model:1"}', '2026-12-07 13:25:19.846357+00');
INSERT INTO fixture_v1.effect_receipts VALUES ('rc_01a250ae266675069b265c4bfdc04069', 'ef_01a250ae257674a1840bb22c62d4a7e2', 'at_01a250ae26557f02998411e6359ba78e', 'succeeded', NULL, '{"output": {"op": "uppercase", "bytes": 52, "sha256": "f6234923e349a6b4977e7096e3ff24914022d0785d39e0f91622d0d7627c973e"}, "artifacts": [{"id": "ar_01a250ae26637b88bafa54a0fff5e2cc", "sha256": "f6234923e349a6b4977e7096e3ff24914022d0785d39e0f91622d0d7627c973e", "media_type": "text/plain; charset=utf-8", "size_bytes": 52}]}', NULL, '2026-12-07 13:25:20.099451+00');
INSERT INTO fixture_v1.effect_receipts VALUES ('rc_01a250ae27717f45a0518aef58102c99', 'ef_01a250ae267d7eae8580defa4d07e0e5', 'at_01a250ae276a7e0e88e4bfa55f9c8ba7', 'succeeded', NULL, '{"action": "final", "output": {"summary": "Upper-cased the goal with text.transform.", "artifact_id": "ar_01a250ae26637b88bafa54a0fff5e2cc"}}', '{"model": "scripted-v1", "provider": "scripted", "input_tokens": 180, "output_tokens": 20, "provider_request_id": "scripted:ag_01a250ae24027f76a98ce200da8356bd:model:2"}', '2026-12-07 13:25:20.369207+00');
INSERT INTO fixture_v1.effect_receipts VALUES ('rc_01a250ae297a7cfeab9f336d171a03d2', 'ef_01a250ae28927a5ebbb7881ca7681009', 'at_01a250ae297570919d6eda317faca64e', 'succeeded', NULL, '{"tool": "artifact.delete", "action": "tool_call", "arguments": {"artifact_id": "x"}}', '{"model": "scripted-v1", "provider": "scripted", "input_tokens": 50, "output_tokens": 10, "provider_request_id": "scripted:ag_01a250ae281976cb8aa39fdf89f16c20:model:1"}', '2026-12-07 13:25:20.890385+00');
INSERT INTO fixture_v1.effect_receipts VALUES ('rc_01a250ae297b727cbdd88f274d64396d', 'ef_01a250ae2893797da366d98b3daa876e', 'at_01a250ae29767cf69a7a88e0b085e211', 'definitely_failed', 'invalid_request', NULL, NULL, '2026-12-07 13:25:20.891746+00');
INSERT INTO fixture_v1.effect_receipts VALUES ('rc_01a250ae297b7e7f8faff7c795f9642f', 'ef_01a250ae289774e78b972014b71bb323', 'at_01a250ae297670c4b0a6766875a89265', 'succeeded', NULL, '{"action": "final", "output": {"summary": "Trust me, it is done.", "artifact_id": "ar_made_up"}}', '{"model": "scripted-v1", "provider": "scripted", "input_tokens": 50, "output_tokens": 10, "provider_request_id": "scripted:ag_01a250ae28327139a7c301d81f75ecea:model:1"}', '2026-12-07 13:25:20.891989+00');


--
-- Data for Name: schema_migrations; Type: TABLE DATA; Schema: fixture_v1; Owner: -
--

INSERT INTO fixture_v1.schema_migrations VALUES (1, '0001_init.sql', '1496da0eb2b60f1f9623b59014ab32def89f7392f9fe68d9466456c76e31defd', '2026-12-07 13:25:18.879145+00');


--
-- Data for Name: swarm_events; Type: TABLE DATA; Schema: fixture_v1; Owner: -
--

INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 1, 'swarm.created', 'swarm', 'sw_01a250ae240075ef920da7a08fd3a079', '{"goal": "Analyze two sample documents and synthesize findings", "template": "scripted-single", "root_agent_id": "ag_01a250ae24027f76a98ce200da8356bd"}', '2026-12-07 13:25:19.488443+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 2, 'agent.created', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 1, "status": "created", "payload": {"goal": "Analyze two sample documents and synthesize findings", "role": "worker", "model": {"model": "scripted-v1", "fixture": "scripted-single", "provider": "scripted"}, "grants": ["text.transform"], "limits": {"max_steps": 20}, "swarm_id": "sw_01a250ae240075ef920da7a08fd3a079"}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae24067ab5946c22b3a40177b2"}', '2026-12-07 13:25:19.488443+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 3, 'agent.scheduled', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 2, "status": "ready", "payload": {}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae24067bc8a879484eb43a130d"}', '2026-12-07 13:25:19.488443+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 4, 'agent.activated', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 3, "status": "running", "payload": {"fence": 1, "work_item_id": "wi_01a250ae240a7960bf74da9c17490255"}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae246479b0a39d57549777f91b"}', '2026-12-07 13:25:19.588479+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 5, 'model.requested', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 4, "status": "waiting_model", "payload": {"turn": 1, "effect_id": "ef_01a250ae246c7ff293d5ab9c8193c3dd", "operation_id": "ag_01a250ae24027f76a98ce200da8356bd:model:1"}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae246c7bd78dd71b4e219e6c78"}', '2026-12-07 13:25:19.596049+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 6, 'model.completed', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 5, "status": "ready", "payload": {"outcome": "succeeded", "effect_id": "ef_01a250ae246c7ff293d5ab9c8193c3dd", "receipt_id": "rc_01a250ae256677ebb8cb074a27596454"}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae25687904bcc74b007e468130"}', '2026-12-07 13:25:19.846357+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 7, 'agent.activated', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 6, "status": "running", "payload": {"fence": 1, "work_item_id": "wi_01a250ae256a73f0b3ed081a30a6b6a0"}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae257172779ec0e334c5ac4752"}', '2026-12-07 13:25:19.857547+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 8, 'tool.requested', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 7, "status": "waiting_tool", "payload": {"tool": "text.transform", "effect_id": "ef_01a250ae257674a1840bb22c62d4a7e2", "operation_id": "ag_01a250ae24027f76a98ce200da8356bd:tool:1"}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae257671e1abd8ed7fc1aa545a"}', '2026-12-07 13:25:19.862793+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 9, 'tool.completed', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 8, "status": "ready", "payload": {"outcome": "succeeded", "effect_id": "ef_01a250ae257674a1840bb22c62d4a7e2", "receipt_id": "rc_01a250ae266675069b265c4bfdc04069", "artifact_ids": ["ar_01a250ae26637b88bafa54a0fff5e2cc"]}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae266a7aaaaeace27d8811abd0"}', '2026-12-07 13:25:20.099451+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 10, 'agent.activated', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 9, "status": "running", "payload": {"fence": 1, "work_item_id": "wi_01a250ae266d7281b49a01a0f4162435"}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae2678710bb205d8deb3ffc26e"}', '2026-12-07 13:25:20.120474+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 11, 'model.requested', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 10, "status": "waiting_model", "payload": {"turn": 2, "effect_id": "ef_01a250ae267d7eae8580defa4d07e0e5", "operation_id": "ag_01a250ae24027f76a98ce200da8356bd:model:2"}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae267d79c28a48ee6e97bf9da0"}', '2026-12-07 13:25:20.125045+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 12, 'model.completed', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 11, "status": "ready", "payload": {"outcome": "succeeded", "effect_id": "ef_01a250ae267d7eae8580defa4d07e0e5", "receipt_id": "rc_01a250ae27717f45a0518aef58102c99"}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae2772729cb88d806f7c577a2a"}', '2026-12-07 13:25:20.369207+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 13, 'agent.activated', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 12, "status": "running", "payload": {"fence": 1, "work_item_id": "wi_01a250ae27747c88966938fea39434d2"}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae277f762a895424403b1f5be4"}', '2026-12-07 13:25:20.383748+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 14, 'agent.completed', 'agent', 'ag_01a250ae24027f76a98ce200da8356bd', '{"seq": 13, "status": "completed", "payload": {"summary": "Upper-cased the goal with text.transform.", "result_ref": "ar_01a250ae26637b88bafa54a0fff5e2cc"}, "agent_id": "ag_01a250ae24027f76a98ce200da8356bd", "event_id": "ev_01a250ae2784717d95532be004147802"}', '2026-12-07 13:25:20.388532+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 15, 'swarm.completed', 'swarm', 'sw_01a250ae240075ef920da7a08fd3a079', '{"status": "completed", "result_ref": "ar_01a250ae26637b88bafa54a0fff5e2cc", "failure_code": null, "root_agent_id": "ag_01a250ae24027f76a98ce200da8356bd"}', '2026-12-07 13:25:20.388532+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28197065a54eef69baca72b0', 1, 'swarm.created', 'swarm', 'sw_01a250ae28197065a54eef69baca72b0', '{"goal": "fixture ungranted-tool", "template": "scripted-single", "root_agent_id": "ag_01a250ae281976cb8aa39fdf89f16c20"}', '2026-12-07 13:25:20.537491+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28197065a54eef69baca72b0', 2, 'agent.created', 'agent', 'ag_01a250ae281976cb8aa39fdf89f16c20', '{"seq": 1, "status": "created", "payload": {"goal": "fixture ungranted-tool", "role": "worker", "model": {"model": "scripted-v1", "fixture": "ungranted-tool", "provider": "scripted"}, "grants": ["text.transform"], "limits": {"max_steps": 20}, "swarm_id": "sw_01a250ae28197065a54eef69baca72b0"}, "agent_id": "ag_01a250ae281976cb8aa39fdf89f16c20", "event_id": "ev_01a250ae281a777bb7072f1226a3555a"}', '2026-12-07 13:25:20.537491+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28197065a54eef69baca72b0', 3, 'agent.scheduled', 'agent', 'ag_01a250ae281976cb8aa39fdf89f16c20', '{"seq": 2, "status": "ready", "payload": {}, "agent_id": "ag_01a250ae281976cb8aa39fdf89f16c20", "event_id": "ev_01a250ae281a75b0a26a44679a620636"}', '2026-12-07 13:25:20.537491+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28327a38a1db51318deb18b7', 1, 'swarm.created', 'swarm', 'sw_01a250ae28327a38a1db51318deb18b7', '{"goal": "fixture unproduced-artifact", "template": "scripted-single", "root_agent_id": "ag_01a250ae28327139a7c301d81f75ecea"}', '2026-12-07 13:25:20.56244+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28327a38a1db51318deb18b7', 2, 'agent.created', 'agent', 'ag_01a250ae28327139a7c301d81f75ecea', '{"seq": 1, "status": "created", "payload": {"goal": "fixture unproduced-artifact", "role": "worker", "model": {"model": "scripted-v1", "fixture": "unproduced-artifact", "provider": "scripted"}, "grants": ["text.transform"], "limits": {"max_steps": 20}, "swarm_id": "sw_01a250ae28327a38a1db51318deb18b7"}, "agent_id": "ag_01a250ae28327139a7c301d81f75ecea", "event_id": "ev_01a250ae2833775eae325d1ad0493835"}', '2026-12-07 13:25:20.56244+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28327a38a1db51318deb18b7', 3, 'agent.scheduled', 'agent', 'ag_01a250ae28327139a7c301d81f75ecea', '{"seq": 2, "status": "ready", "payload": {}, "agent_id": "ag_01a250ae28327139a7c301d81f75ecea", "event_id": "ev_01a250ae28337f208cbf863181e1298b"}', '2026-12-07 13:25:20.56244+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae284478bd803a9aca8de899b7', 1, 'swarm.created', 'swarm', 'sw_01a250ae284478bd803a9aca8de899b7', '{"goal": "fixture provider-error", "template": "scripted-single", "root_agent_id": "ag_01a250ae28457cbda047c7e3ef8994ad"}', '2026-12-07 13:25:20.580926+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae284478bd803a9aca8de899b7', 2, 'agent.created', 'agent', 'ag_01a250ae28457cbda047c7e3ef8994ad', '{"seq": 1, "status": "created", "payload": {"goal": "fixture provider-error", "role": "worker", "model": {"model": "scripted-v1", "fixture": "provider-error", "provider": "scripted"}, "grants": ["text.transform"], "limits": {"max_steps": 20}, "swarm_id": "sw_01a250ae284478bd803a9aca8de899b7"}, "agent_id": "ag_01a250ae28457cbda047c7e3ef8994ad", "event_id": "ev_01a250ae28467b4f8dd28e8e756bdabe"}', '2026-12-07 13:25:20.580926+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae284478bd803a9aca8de899b7', 3, 'agent.scheduled', 'agent', 'ag_01a250ae28457cbda047c7e3ef8994ad', '{"seq": 2, "status": "ready", "payload": {}, "agent_id": "ag_01a250ae28457cbda047c7e3ef8994ad", "event_id": "ev_01a250ae28467f618543811649f473c6"}', '2026-12-07 13:25:20.580926+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28197065a54eef69baca72b0', 4, 'agent.activated', 'agent', 'ag_01a250ae281976cb8aa39fdf89f16c20', '{"seq": 3, "status": "running", "payload": {"fence": 1, "work_item_id": "wi_01a250ae281b73a5a5cde6e41bd8563f"}, "agent_id": "ag_01a250ae281976cb8aa39fdf89f16c20", "event_id": "ev_01a250ae288c73df95a84f07e4fa2652"}', '2026-12-07 13:25:20.652139+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28197065a54eef69baca72b0', 5, 'model.requested', 'agent', 'ag_01a250ae281976cb8aa39fdf89f16c20', '{"seq": 4, "status": "waiting_model", "payload": {"turn": 1, "effect_id": "ef_01a250ae28927a5ebbb7881ca7681009", "operation_id": "ag_01a250ae281976cb8aa39fdf89f16c20:model:1"}, "agent_id": "ag_01a250ae281976cb8aa39fdf89f16c20", "event_id": "ev_01a250ae289275a8be701898161f1a98"}', '2026-12-07 13:25:20.65853+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae284478bd803a9aca8de899b7', 6, 'model.completed', 'agent', 'ag_01a250ae28457cbda047c7e3ef8994ad', '{"seq": 5, "status": "ready", "payload": {"outcome": "definitely_failed", "effect_id": "ef_01a250ae2893797da366d98b3daa876e", "receipt_id": "rc_01a250ae297b727cbdd88f274d64396d"}, "agent_id": "ag_01a250ae28457cbda047c7e3ef8994ad", "event_id": "ev_01a250ae297d777aaf2f04360272c6e8"}', '2026-12-07 13:25:20.891746+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28197065a54eef69baca72b0', 7, 'agent.activated', 'agent', 'ag_01a250ae281976cb8aa39fdf89f16c20', '{"seq": 6, "status": "running", "payload": {"fence": 1, "work_item_id": "wi_01a250ae297e778293f7e5a4c4f36c15"}, "agent_id": "ag_01a250ae281976cb8aa39fdf89f16c20", "event_id": "ev_01a250ae299b7e11ba41b3cb74d13725"}', '2026-12-07 13:25:20.923822+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28197065a54eef69baca72b0', 8, 'agent.failed', 'agent', 'ag_01a250ae281976cb8aa39fdf89f16c20', '{"seq": 7, "status": "failed", "payload": {"code": "policy_denied", "message": "tool \"artifact.delete\" is not granted"}, "agent_id": "ag_01a250ae281976cb8aa39fdf89f16c20", "event_id": "ev_01a250ae29a37942b5eca95dd3e42191"}', '2026-12-07 13:25:20.931027+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28197065a54eef69baca72b0', 9, 'swarm.failed', 'swarm', 'sw_01a250ae28197065a54eef69baca72b0', '{"status": "failed", "result_ref": null, "failure_code": "policy_denied", "root_agent_id": "ag_01a250ae281976cb8aa39fdf89f16c20"}', '2026-12-07 13:25:20.931027+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae284478bd803a9aca8de899b7', 4, 'agent.activated', 'agent', 'ag_01a250ae28457cbda047c7e3ef8994ad', '{"seq": 3, "status": "running", "payload": {"fence": 1, "work_item_id": "wi_01a250ae28477e8fa93da5e9e0cba462"}, "agent_id": "ag_01a250ae28457cbda047c7e3ef8994ad", "event_id": "ev_01a250ae288c7f62b9c9e7aa35e103e6"}', '2026-12-07 13:25:20.65284+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28327a38a1db51318deb18b7', 4, 'agent.activated', 'agent', 'ag_01a250ae28327139a7c301d81f75ecea', '{"seq": 3, "status": "running", "payload": {"fence": 1, "work_item_id": "wi_01a250ae28357b5ca76dc8eac9c8458c"}, "agent_id": "ag_01a250ae28327139a7c301d81f75ecea", "event_id": "ev_01a250ae288e77cf88c0bd432856248c"}', '2026-12-07 13:25:20.654032+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae284478bd803a9aca8de899b7', 5, 'model.requested', 'agent', 'ag_01a250ae28457cbda047c7e3ef8994ad', '{"seq": 4, "status": "waiting_model", "payload": {"turn": 1, "effect_id": "ef_01a250ae2893797da366d98b3daa876e", "operation_id": "ag_01a250ae28457cbda047c7e3ef8994ad:model:1"}, "agent_id": "ag_01a250ae28457cbda047c7e3ef8994ad", "event_id": "ev_01a250ae289370edb2e0c5343941153f"}', '2026-12-07 13:25:20.659845+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28327a38a1db51318deb18b7', 5, 'model.requested', 'agent', 'ag_01a250ae28327139a7c301d81f75ecea', '{"seq": 4, "status": "waiting_model", "payload": {"turn": 1, "effect_id": "ef_01a250ae289774e78b972014b71bb323", "operation_id": "ag_01a250ae28327139a7c301d81f75ecea:model:1"}, "agent_id": "ag_01a250ae28327139a7c301d81f75ecea", "event_id": "ev_01a250ae2897742a86c060a0f8d172e1"}', '2026-12-07 13:25:20.663006+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28197065a54eef69baca72b0', 6, 'model.completed', 'agent', 'ag_01a250ae281976cb8aa39fdf89f16c20', '{"seq": 5, "status": "ready", "payload": {"outcome": "succeeded", "effect_id": "ef_01a250ae28927a5ebbb7881ca7681009", "receipt_id": "rc_01a250ae297a7cfeab9f336d171a03d2"}, "agent_id": "ag_01a250ae281976cb8aa39fdf89f16c20", "event_id": "ev_01a250ae297c789e839fb30ca3b29378"}', '2026-12-07 13:25:20.890385+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28327a38a1db51318deb18b7', 6, 'model.completed', 'agent', 'ag_01a250ae28327139a7c301d81f75ecea', '{"seq": 5, "status": "ready", "payload": {"outcome": "succeeded", "effect_id": "ef_01a250ae289774e78b972014b71bb323", "receipt_id": "rc_01a250ae297b7e7f8faff7c795f9642f"}, "agent_id": "ag_01a250ae28327139a7c301d81f75ecea", "event_id": "ev_01a250ae297e7348bd6a35cf892d1f12"}', '2026-12-07 13:25:20.891989+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28327a38a1db51318deb18b7', 7, 'agent.activated', 'agent', 'ag_01a250ae28327139a7c301d81f75ecea', '{"seq": 6, "status": "running", "payload": {"fence": 1, "work_item_id": "wi_01a250ae297f7c3eb17a3a993185537b"}, "agent_id": "ag_01a250ae28327139a7c301d81f75ecea", "event_id": "ev_01a250ae299b70b2aab7723b72ce8ff1"}', '2026-12-07 13:25:20.923821+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae284478bd803a9aca8de899b7', 7, 'agent.activated', 'agent', 'ag_01a250ae28457cbda047c7e3ef8994ad', '{"seq": 6, "status": "running", "payload": {"fence": 1, "work_item_id": "wi_01a250ae297f7d57a65e32e3ec3cddf8"}, "agent_id": "ag_01a250ae28457cbda047c7e3ef8994ad", "event_id": "ev_01a250ae299b7f3e9fcbfaad7671ef05"}', '2026-12-07 13:25:20.923838+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae284478bd803a9aca8de899b7', 8, 'agent.failed', 'agent', 'ag_01a250ae28457cbda047c7e3ef8994ad', '{"seq": 7, "status": "failed", "payload": {"code": "model_failed", "message": "model effect ef_01a250ae2893797da366d98b3daa876e: definitely_failed"}, "agent_id": "ag_01a250ae28457cbda047c7e3ef8994ad", "event_id": "ev_01a250ae29a37f3382729c005583cfe1"}', '2026-12-07 13:25:20.931649+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28327a38a1db51318deb18b7', 8, 'agent.failed', 'agent', 'ag_01a250ae28327139a7c301d81f75ecea', '{"seq": 7, "status": "failed", "payload": {"code": "output_contract_violation", "message": "artifact \"ar_made_up\" was not produced by this agent"}, "agent_id": "ag_01a250ae28327139a7c301d81f75ecea", "event_id": "ev_01a250ae29a676988ec1aab1aaff159f"}', '2026-12-07 13:25:20.934486+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae284478bd803a9aca8de899b7', 9, 'swarm.failed', 'swarm', 'sw_01a250ae284478bd803a9aca8de899b7', '{"status": "failed", "result_ref": null, "failure_code": "model_failed", "root_agent_id": "ag_01a250ae28457cbda047c7e3ef8994ad"}', '2026-12-07 13:25:20.931649+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae28327a38a1db51318deb18b7', 9, 'swarm.failed', 'swarm', 'sw_01a250ae28327a38a1db51318deb18b7', '{"status": "failed", "result_ref": null, "failure_code": "output_contract_violation", "root_agent_id": "ag_01a250ae28327139a7c301d81f75ecea"}', '2026-12-07 13:25:20.934486+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae35597e98a437b5b4ec0256d9', 1, 'swarm.created', 'swarm', 'sw_01a250ae35597e98a437b5b4ec0256d9', '{"goal": "queued, never run", "template": "scripted-single", "root_agent_id": "ag_01a250ae355b71e89f4c72222d919705"}', '2026-12-07 13:25:23.929955+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae35597e98a437b5b4ec0256d9', 2, 'agent.created', 'agent', 'ag_01a250ae355b71e89f4c72222d919705', '{"seq": 1, "status": "created", "payload": {"goal": "queued, never run", "role": "worker", "model": {"model": "scripted-v1", "fixture": "scripted-single", "provider": "scripted"}, "grants": ["text.transform"], "limits": {"max_steps": 20}, "swarm_id": "sw_01a250ae35597e98a437b5b4ec0256d9"}, "agent_id": "ag_01a250ae355b71e89f4c72222d919705", "event_id": "ev_01a250ae355f7491be373a00adac451e"}', '2026-12-07 13:25:23.929955+00');
INSERT INTO fixture_v1.swarm_events VALUES ('sw_01a250ae35597e98a437b5b4ec0256d9', 3, 'agent.scheduled', 'agent', 'ag_01a250ae355b71e89f4c72222d919705', '{"seq": 2, "status": "ready", "payload": {}, "agent_id": "ag_01a250ae355b71e89f4c72222d919705", "event_id": "ev_01a250ae355f77c7a163fd6fca6ef451"}', '2026-12-07 13:25:23.929955+00');


--
-- Data for Name: swarms; Type: TABLE DATA; Schema: fixture_v1; Owner: -
--

INSERT INTO fixture_v1.swarms VALUES ('sw_01a250ae28197065a54eef69baca72b0', 'local', 'fixture ungranted-tool', 'scripted-single', 'failed', 2, '{"max_depth": 3, "max_agents": 16, "max_total_steps": 200, "max_cost_microusd": 2000000, "max_steps_per_agent": 20}', '{"fixture": "ungranted-tool"}', 'ag_01a250ae281976cb8aa39fdf89f16c20', 9, '2026-12-07 13:25:20.537491+00', '2026-12-07 13:25:20.931027+00');
INSERT INTO fixture_v1.swarms VALUES ('sw_01a250ae35597e98a437b5b4ec0256d9', 'local', 'queued, never run', 'scripted-single', 'running', 1, '{"max_depth": 3, "max_agents": 16, "max_total_steps": 200, "max_cost_microusd": 2000000, "max_steps_per_agent": 20}', '{"fixture": "scripted-single"}', 'ag_01a250ae355b71e89f4c72222d919705', 3, '2026-12-07 13:25:23.929955+00', '2026-12-07 13:25:23.929955+00');
INSERT INTO fixture_v1.swarms VALUES ('sw_01a250ae240075ef920da7a08fd3a079', 'local', 'Analyze two sample documents and synthesize findings', 'scripted-single', 'completed', 2, '{"max_depth": 3, "max_agents": 16, "max_total_steps": 200, "max_cost_microusd": 2000000, "max_steps_per_agent": 20}', '{"fixture": "scripted-single"}', 'ag_01a250ae24027f76a98ce200da8356bd', 15, '2026-12-07 13:25:19.488443+00', '2026-12-07 13:25:20.388532+00');
INSERT INTO fixture_v1.swarms VALUES ('sw_01a250ae284478bd803a9aca8de899b7', 'local', 'fixture provider-error', 'scripted-single', 'failed', 2, '{"max_depth": 3, "max_agents": 16, "max_total_steps": 200, "max_cost_microusd": 2000000, "max_steps_per_agent": 20}', '{"fixture": "provider-error"}', 'ag_01a250ae28457cbda047c7e3ef8994ad', 9, '2026-12-07 13:25:20.580926+00', '2026-12-07 13:25:20.931649+00');
INSERT INTO fixture_v1.swarms VALUES ('sw_01a250ae28327a38a1db51318deb18b7', 'local', 'fixture unproduced-artifact', 'scripted-single', 'failed', 2, '{"max_depth": 3, "max_agents": 16, "max_total_steps": 200, "max_cost_microusd": 2000000, "max_steps_per_agent": 20}', '{"fixture": "unproduced-artifact"}', 'ag_01a250ae28327139a7c301d81f75ecea', 9, '2026-12-07 13:25:20.56244+00', '2026-12-07 13:25:20.934486+00');


--
-- Data for Name: work_items; Type: TABLE DATA; Schema: fixture_v1; Owner: -
--

INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae240a7960bf74da9c17490255', 'step:ag_01a250ae24027f76a98ce200da8356bd:2', 'agent.step', 'sw_01a250ae240075ef920da7a08fd3a079', 'ag_01a250ae24027f76a98ce200da8356bd', NULL, 'done', '2026-12-07 13:25:19.4984+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:19.488443+00', '2026-12-07 13:25:19.600036+00', '2026-12-07 13:25:19.600036+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae246e7d7b877e79c24bc2cf51', 'effect:ef_01a250ae246c7ff293d5ab9c8193c3dd', 'model.invoke', 'sw_01a250ae240075ef920da7a08fd3a079', 'ag_01a250ae24027f76a98ce200da8356bd', 'ef_01a250ae246c7ff293d5ab9c8193c3dd', 'done', '2026-12-07 13:25:19.599033+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:19.596049+00', '2026-12-07 13:25:19.850636+00', '2026-12-07 13:25:19.850636+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae256a73f0b3ed081a30a6b6a0', 'step:ag_01a250ae24027f76a98ce200da8356bd:5', 'agent.step', 'sw_01a250ae240075ef920da7a08fd3a079', 'ag_01a250ae24027f76a98ce200da8356bd', NULL, 'done', '2026-12-07 13:25:19.850112+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:19.846357+00', '2026-12-07 13:25:19.864502+00', '2026-12-07 13:25:19.864502+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae25787b77b15a83370cc23279', 'effect:ef_01a250ae257674a1840bb22c62d4a7e2', 'tool.invoke', 'sw_01a250ae240075ef920da7a08fd3a079', 'ag_01a250ae24027f76a98ce200da8356bd', 'ef_01a250ae257674a1840bb22c62d4a7e2', 'done', '2026-12-07 13:25:19.864091+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:19.862793+00', '2026-12-07 13:25:20.109991+00', '2026-12-07 13:25:20.109991+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae266d7281b49a01a0f4162435', 'step:ag_01a250ae24027f76a98ce200da8356bd:8', 'agent.step', 'sw_01a250ae240075ef920da7a08fd3a079', 'ag_01a250ae24027f76a98ce200da8356bd', NULL, 'done', '2026-12-07 13:25:20.109337+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:20.099451+00', '2026-12-07 13:25:20.128114+00', '2026-12-07 13:25:20.128114+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae267f7db0852fc3a7e4c55d66', 'effect:ef_01a250ae267d7eae8580defa4d07e0e5', 'model.invoke', 'sw_01a250ae240075ef920da7a08fd3a079', 'ag_01a250ae24027f76a98ce200da8356bd', 'ef_01a250ae267d7eae8580defa4d07e0e5', 'done', '2026-12-07 13:25:20.127724+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:20.125045+00', '2026-12-07 13:25:20.37302+00', '2026-12-07 13:25:20.37302+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae27747c88966938fea39434d2', 'step:ag_01a250ae24027f76a98ce200da8356bd:11', 'agent.step', 'sw_01a250ae240075ef920da7a08fd3a079', 'ag_01a250ae24027f76a98ce200da8356bd', NULL, 'done', '2026-12-07 13:25:20.372508+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:20.369207+00', '2026-12-07 13:25:20.391616+00', '2026-12-07 13:25:20.391616+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae281b73a5a5cde6e41bd8563f', 'step:ag_01a250ae281976cb8aa39fdf89f16c20:2', 'agent.step', 'sw_01a250ae28197065a54eef69baca72b0', 'ag_01a250ae281976cb8aa39fdf89f16c20', NULL, 'done', '2026-12-07 13:25:20.539664+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:20.537491+00', '2026-12-07 13:25:20.66191+00', '2026-12-07 13:25:20.66191+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae28477e8fa93da5e9e0cba462', 'step:ag_01a250ae28457cbda047c7e3ef8994ad:2', 'agent.step', 'sw_01a250ae284478bd803a9aca8de899b7', 'ag_01a250ae28457cbda047c7e3ef8994ad', NULL, 'done', '2026-12-07 13:25:20.583708+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:20.580926+00', '2026-12-07 13:25:20.66307+00', '2026-12-07 13:25:20.66307+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae28357b5ca76dc8eac9c8458c', 'step:ag_01a250ae28327139a7c301d81f75ecea:2', 'agent.step', 'sw_01a250ae28327a38a1db51318deb18b7', 'ag_01a250ae28327139a7c301d81f75ecea', NULL, 'done', '2026-12-07 13:25:20.565547+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:20.56244+00', '2026-12-07 13:25:20.666482+00', '2026-12-07 13:25:20.666482+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae28957ea4961946a9fee59d8d', 'effect:ef_01a250ae28927a5ebbb7881ca7681009', 'model.invoke', 'sw_01a250ae28197065a54eef69baca72b0', 'ag_01a250ae281976cb8aa39fdf89f16c20', 'ef_01a250ae28927a5ebbb7881ca7681009', 'done', '2026-12-07 13:25:20.661358+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:20.65853+00', '2026-12-07 13:25:20.894852+00', '2026-12-07 13:25:20.894852+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae289673f8b20c9251462632b4', 'effect:ef_01a250ae2893797da366d98b3daa876e', 'model.invoke', 'sw_01a250ae284478bd803a9aca8de899b7', 'ag_01a250ae28457cbda047c7e3ef8994ad', 'ef_01a250ae2893797da366d98b3daa876e', 'done', '2026-12-07 13:25:20.662465+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:20.659845+00', '2026-12-07 13:25:20.895863+00', '2026-12-07 13:25:20.895863+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae28997e0e90d17d186e71d015', 'effect:ef_01a250ae289774e78b972014b71bb323', 'model.invoke', 'sw_01a250ae28327a38a1db51318deb18b7', 'ag_01a250ae28327139a7c301d81f75ecea', 'ef_01a250ae289774e78b972014b71bb323', 'done', '2026-12-07 13:25:20.665786+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:20.663006+00', '2026-12-07 13:25:20.896273+00', '2026-12-07 13:25:20.896274+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae297e778293f7e5a4c4f36c15', 'step:ag_01a250ae281976cb8aa39fdf89f16c20:5', 'agent.step', 'sw_01a250ae28197065a54eef69baca72b0', 'ag_01a250ae281976cb8aa39fdf89f16c20', NULL, 'done', '2026-12-07 13:25:20.89429+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:20.890385+00', '2026-12-07 13:25:20.936648+00', '2026-12-07 13:25:20.936648+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae297f7d57a65e32e3ec3cddf8', 'step:ag_01a250ae28457cbda047c7e3ef8994ad:5', 'agent.step', 'sw_01a250ae284478bd803a9aca8de899b7', 'ag_01a250ae28457cbda047c7e3ef8994ad', NULL, 'done', '2026-12-07 13:25:20.895287+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:20.891746+00', '2026-12-07 13:25:20.938234+00', '2026-12-07 13:25:20.938234+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae297f7c3eb17a3a993185537b', 'step:ag_01a250ae28327139a7c301d81f75ecea:5', 'agent.step', 'sw_01a250ae28327a38a1db51318deb18b7', 'ag_01a250ae28327139a7c301d81f75ecea', NULL, 'done', '2026-12-07 13:25:20.895752+00', 0, 1, NULL, NULL, 1, '2026-12-07 13:25:20.891989+00', '2026-12-07 13:25:20.939329+00', '2026-12-07 13:25:20.939329+00');
INSERT INTO fixture_v1.work_items VALUES ('wi_01a250ae356472a0810226a304689c10', 'step:ag_01a250ae355b71e89f4c72222d919705:2', 'agent.step', 'sw_01a250ae35597e98a437b5b4ec0256d9', 'ag_01a250ae355b71e89f4c72222d919705', NULL, 'ready', '2026-12-07 13:25:23.941096+00', 0, 0, NULL, NULL, 0, '2026-12-07 13:25:23.929955+00', '2026-12-07 13:25:23.929955+00', NULL);


--
-- Name: agent_events agent_events_event_id_key; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.agent_events
    ADD CONSTRAINT agent_events_event_id_key UNIQUE (event_id);


--
-- Name: agent_events agent_events_pkey; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.agent_events
    ADD CONSTRAINT agent_events_pkey PRIMARY KEY (agent_id, seq);


--
-- Name: agents agents_pkey; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.agents
    ADD CONSTRAINT agents_pkey PRIMARY KEY (id);


--
-- Name: agents agents_swarm_id_id_key; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.agents
    ADD CONSTRAINT agents_swarm_id_id_key UNIQUE (swarm_id, id);


--
-- Name: artifacts artifacts_pkey; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.artifacts
    ADD CONSTRAINT artifacts_pkey PRIMARY KEY (id);


--
-- Name: artifacts artifacts_swarm_id_sha256_key; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.artifacts
    ADD CONSTRAINT artifacts_swarm_id_sha256_key UNIQUE (swarm_id, sha256);


--
-- Name: commands commands_pkey; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.commands
    ADD CONSTRAINT commands_pkey PRIMARY KEY (owner_id, idempotency_key);


--
-- Name: effect_attempts effect_attempts_effect_id_attempt_no_key; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.effect_attempts
    ADD CONSTRAINT effect_attempts_effect_id_attempt_no_key UNIQUE (effect_id, attempt_no);


--
-- Name: effect_attempts effect_attempts_pkey; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.effect_attempts
    ADD CONSTRAINT effect_attempts_pkey PRIMARY KEY (id);


--
-- Name: effect_intents effect_intents_operation_id_key; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.effect_intents
    ADD CONSTRAINT effect_intents_operation_id_key UNIQUE (operation_id);


--
-- Name: effect_intents effect_intents_pkey; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.effect_intents
    ADD CONSTRAINT effect_intents_pkey PRIMARY KEY (id);


--
-- Name: effect_receipts effect_receipts_attempt_id_key; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.effect_receipts
    ADD CONSTRAINT effect_receipts_attempt_id_key UNIQUE (attempt_id);


--
-- Name: effect_receipts effect_receipts_pkey; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.effect_receipts
    ADD CONSTRAINT effect_receipts_pkey PRIMARY KEY (id);


--
-- Name: schema_migrations schema_migrations_pkey; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.schema_migrations
    ADD CONSTRAINT schema_migrations_pkey PRIMARY KEY (version);


--
-- Name: swarm_events swarm_events_pkey; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.swarm_events
    ADD CONSTRAINT swarm_events_pkey PRIMARY KEY (swarm_id, cursor);


--
-- Name: swarms swarms_pkey; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.swarms
    ADD CONSTRAINT swarms_pkey PRIMARY KEY (id);


--
-- Name: work_items work_items_logical_key_key; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.work_items
    ADD CONSTRAINT work_items_logical_key_key UNIQUE (logical_key);


--
-- Name: work_items work_items_pkey; Type: CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.work_items
    ADD CONSTRAINT work_items_pkey PRIMARY KEY (id);


--
-- Name: agents_parent_idx; Type: INDEX; Schema: fixture_v1; Owner: -
--

CREATE INDEX agents_parent_idx ON fixture_v1.agents USING btree (parent_id) WHERE (parent_id IS NOT NULL);


--
-- Name: agents_swarm_status_idx; Type: INDEX; Schema: fixture_v1; Owner: -
--

CREATE INDEX agents_swarm_status_idx ON fixture_v1.agents USING btree (swarm_id, status);


--
-- Name: effect_intents_agent_idx; Type: INDEX; Schema: fixture_v1; Owner: -
--

CREATE INDEX effect_intents_agent_idx ON fixture_v1.effect_intents USING btree (agent_id);


--
-- Name: effect_receipts_one_known_outcome; Type: INDEX; Schema: fixture_v1; Owner: -
--

CREATE UNIQUE INDEX effect_receipts_one_known_outcome ON fixture_v1.effect_receipts USING btree (effect_id) WHERE (outcome <> 'unknown'::text);


--
-- Name: swarms_owner_id_idx; Type: INDEX; Schema: fixture_v1; Owner: -
--

CREATE INDEX swarms_owner_id_idx ON fixture_v1.swarms USING btree (owner_id, id DESC);


--
-- Name: swarms_owner_status_idx; Type: INDEX; Schema: fixture_v1; Owner: -
--

CREATE INDEX swarms_owner_status_idx ON fixture_v1.swarms USING btree (owner_id, status);


--
-- Name: work_items_leased_idx; Type: INDEX; Schema: fixture_v1; Owner: -
--

CREATE INDEX work_items_leased_idx ON fixture_v1.work_items USING btree (lease_until) WHERE (state = 'leased'::text);


--
-- Name: work_items_one_active_step; Type: INDEX; Schema: fixture_v1; Owner: -
--

CREATE UNIQUE INDEX work_items_one_active_step ON fixture_v1.work_items USING btree (agent_id) WHERE ((kind = 'agent.step'::text) AND (state = ANY (ARRAY['ready'::text, 'leased'::text])));


--
-- Name: work_items_ready_idx; Type: INDEX; Schema: fixture_v1; Owner: -
--

CREATE INDEX work_items_ready_idx ON fixture_v1.work_items USING btree (kind, priority DESC, available_at, id) WHERE (state = 'ready'::text);


--
-- Name: agent_events agent_events_append_only; Type: TRIGGER; Schema: fixture_v1; Owner: -
--

CREATE TRIGGER agent_events_append_only BEFORE DELETE OR UPDATE ON fixture_v1.agent_events FOR EACH ROW EXECUTE FUNCTION fixture_v1.ong_forbid_mutation();


--
-- Name: effect_receipts effect_receipts_append_only; Type: TRIGGER; Schema: fixture_v1; Owner: -
--

CREATE TRIGGER effect_receipts_append_only BEFORE DELETE OR UPDATE ON fixture_v1.effect_receipts FOR EACH ROW EXECUTE FUNCTION fixture_v1.ong_forbid_mutation();


--
-- Name: swarm_events swarm_events_append_only; Type: TRIGGER; Schema: fixture_v1; Owner: -
--

CREATE TRIGGER swarm_events_append_only BEFORE DELETE OR UPDATE ON fixture_v1.swarm_events FOR EACH ROW EXECUTE FUNCTION fixture_v1.ong_forbid_mutation();


--
-- Name: agent_events agent_events_agent_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.agent_events
    ADD CONSTRAINT agent_events_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES fixture_v1.agents(id);


--
-- Name: agents agents_swarm_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.agents
    ADD CONSTRAINT agents_swarm_id_fkey FOREIGN KEY (swarm_id) REFERENCES fixture_v1.swarms(id);


--
-- Name: agents agents_swarm_id_parent_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.agents
    ADD CONSTRAINT agents_swarm_id_parent_id_fkey FOREIGN KEY (swarm_id, parent_id) REFERENCES fixture_v1.agents(swarm_id, id);


--
-- Name: artifacts artifacts_producer_effect_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.artifacts
    ADD CONSTRAINT artifacts_producer_effect_id_fkey FOREIGN KEY (producer_effect_id) REFERENCES fixture_v1.effect_intents(id);


--
-- Name: artifacts artifacts_swarm_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.artifacts
    ADD CONSTRAINT artifacts_swarm_id_fkey FOREIGN KEY (swarm_id) REFERENCES fixture_v1.swarms(id);


--
-- Name: commands commands_swarm_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.commands
    ADD CONSTRAINT commands_swarm_id_fkey FOREIGN KEY (swarm_id) REFERENCES fixture_v1.swarms(id) DEFERRABLE INITIALLY DEFERRED;


--
-- Name: effect_attempts effect_attempts_effect_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.effect_attempts
    ADD CONSTRAINT effect_attempts_effect_id_fkey FOREIGN KEY (effect_id) REFERENCES fixture_v1.effect_intents(id);


--
-- Name: effect_intents effect_intents_agent_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.effect_intents
    ADD CONSTRAINT effect_intents_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES fixture_v1.agents(id);


--
-- Name: effect_intents effect_intents_swarm_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.effect_intents
    ADD CONSTRAINT effect_intents_swarm_id_fkey FOREIGN KEY (swarm_id) REFERENCES fixture_v1.swarms(id);


--
-- Name: effect_receipts effect_receipts_attempt_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.effect_receipts
    ADD CONSTRAINT effect_receipts_attempt_id_fkey FOREIGN KEY (attempt_id) REFERENCES fixture_v1.effect_attempts(id);


--
-- Name: effect_receipts effect_receipts_effect_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.effect_receipts
    ADD CONSTRAINT effect_receipts_effect_id_fkey FOREIGN KEY (effect_id) REFERENCES fixture_v1.effect_intents(id);


--
-- Name: swarm_events swarm_events_swarm_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.swarm_events
    ADD CONSTRAINT swarm_events_swarm_id_fkey FOREIGN KEY (swarm_id) REFERENCES fixture_v1.swarms(id);


--
-- Name: swarms swarms_root_agent_fk; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.swarms
    ADD CONSTRAINT swarms_root_agent_fk FOREIGN KEY (id, root_agent_id) REFERENCES fixture_v1.agents(swarm_id, id) DEFERRABLE INITIALLY DEFERRED;


--
-- Name: work_items work_items_agent_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.work_items
    ADD CONSTRAINT work_items_agent_id_fkey FOREIGN KEY (agent_id) REFERENCES fixture_v1.agents(id);


--
-- Name: work_items work_items_effect_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.work_items
    ADD CONSTRAINT work_items_effect_id_fkey FOREIGN KEY (effect_id) REFERENCES fixture_v1.effect_intents(id);


--
-- Name: work_items work_items_swarm_id_fkey; Type: FK CONSTRAINT; Schema: fixture_v1; Owner: -
--

ALTER TABLE ONLY fixture_v1.work_items
    ADD CONSTRAINT work_items_swarm_id_fkey FOREIGN KEY (swarm_id) REFERENCES fixture_v1.swarms(id);


--
-- PostgreSQL database dump complete
--


