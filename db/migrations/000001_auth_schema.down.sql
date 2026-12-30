-- Also removes the logins SuperTokens keeps here. Restart SuperTokens after
-- migrating up again, so that it recreates its tables.
DROP SCHEMA IF EXISTS auth CASCADE;
