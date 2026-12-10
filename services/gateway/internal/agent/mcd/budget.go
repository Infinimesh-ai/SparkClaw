package mcd

import "time"

const McdBudgetExceeded = "未下单：本单所需查询超出单次点餐额度，请减少餐品后重试"

// Favorites may be checked before the store question; mcdAffordsStorePrefetch
// decides how many fit, and this is only an outer bound.
const McdMaxFavoriteChecks = 5

// A defaulted pickup slot must still be comfortably in the future when the cart
// is written, so the quote and a slow payment approval do not race its start.
const McdPickupLead = 3 * time.Minute
