package trading

import (
	"fmt"
	"math/big"
	"strconv"
	"strings"
)

// Relative stakes use available cash inside the order transaction. Round down
// to whole cents so a percentage never commits more cash than requested.
func stakePercent(raw string) (int64, bool) {
	if raw == "all" {
		return 10000, true
	}
	value, ok := strings.CutSuffix(raw, "%")
	if !ok || !moneyPattern.MatchString(value) {
		return 0, false
	}
	n, ok := scaled(value, 100)
	return n, ok && n <= 10000
}
func stakeCents(raw string, available int64) (int64, bool) {
	if pct, ok := stakePercent(raw); ok {
		return (available/10000)*pct + (available%10000)*pct/10000, true
	}
	if !moneyPattern.MatchString(raw) {
		return 0, false
	}
	return scaled(raw, 100)
}

const maxLeverage = 10

func orderLeverage(raw string) (int64, bool) {
	if raw == "" {
		return 1, true
	}
	n, err := strconv.ParseInt(raw, 10, 32)
	return n, err == nil && n >= 1 && n <= maxLeverage
}
func (o Order) multiple() int64 { return max(1, o.Leverage) }
func (o Order) riskNotice() string {
	leverage := o.multiple()
	move := strings.TrimRight(strings.TrimRight(strconv.FormatFloat(100/float64(leverage), 'f', 2, 64), "0"), ".")
	if 10000%leverage != 0 {
		move = "roughly " + move
	}
	direction := "drop"
	if o.Side == "short" {
		direction = "rise"
	}
	return fmt.Sprintf("Order #%d at %d× risks the full $%s stake on a %s%% %s from entry.", o.ID, leverage, dollars(o.Stake), move, direction)
}

func (o Order) exposure() string {
	value := new(big.Int).Mul(big.NewInt(o.Stake), big.NewInt(o.multiple()))
	// Format cents without overflowing when multiplying a large play balance.
	digits := value.String()
	if len(digits) < 3 {
		digits = strings.Repeat("0", 3-len(digits)) + digits
	}
	return digits[:len(digits)-2] + "." + digits[len(digits)-2:]
}

func (st Stop) display() string {
	if st.Value == 0 {
		return "none"
	}
	if st.Percent {
		return st.Value.String() + "%"
	}
	return st.Value.String()
}
