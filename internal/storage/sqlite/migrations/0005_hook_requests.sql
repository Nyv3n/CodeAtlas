-- The connect briefing asks on every agent request whether a file of the account ever arrived through the editor
-- hook for the project. Without this index the question reads the account's whole request history when the answer
-- is no. The index holds the hook's requests only.
CREATE INDEX req_hook ON requests (account_id, project_id) WHERE channel = 'hook';
