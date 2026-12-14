# Search

Piko builds a search index for each collection at build time. The index stores terms, postings and document metadata.

Fast mode normalises terms. Smart mode adds stemming, phonetic matching and fuzzy search, so a query such as "seach indx" still finds the search index page.

Query the index from a component template or from a server action.
