package workflowprofile

// PageCursorRefKind is the kind of the ref that carries the cursor of a
// paged tool result. A repeat node that reads every page binds the next
// call's cursor argument from it.
const PageCursorRefKind = "page_cursor"
