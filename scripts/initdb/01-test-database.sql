-- Runs once, when the local data volume is first created.
-- Integration tests use this database; each test creates and drops its own schema.
CREATE DATABASE ong_test;
