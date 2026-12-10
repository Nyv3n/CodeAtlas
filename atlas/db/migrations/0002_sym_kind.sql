-- Type lookups list the subtypes of a type: reach a library's types without walking all its entries.
CREATE INDEX sym_kind ON symbols(lib_id, kind);
