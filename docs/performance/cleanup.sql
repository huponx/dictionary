-- Removes the data of the seed user. No foreign key reaches the user any more, so each table is cleared by its own
-- delete; the review state, the log and the category links go with the words and the categories (foreign keys inside
-- the dictionary cascade). A real account is purged in batches (see README, "Deleting an account").
DELETE FROM dictionary_saved_words WHERE user_id = '00000000-0000-0000-0000-0000000000aa';
DELETE FROM dictionary_categories WHERE user_id = '00000000-0000-0000-0000-0000000000aa';
DELETE FROM dictionary_review_log WHERE user_id = '00000000-0000-0000-0000-0000000000aa';
DELETE FROM dictionary_user_stats WHERE user_id = '00000000-0000-0000-0000-0000000000aa';
