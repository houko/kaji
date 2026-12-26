package orders

// PhoneStudio is the active host's company for the phone's pages: its roster, its missions and what is being written to them. The shell makes one for each host and keeps it while pages come and go.
type PhoneStudio struct {
	Control *ControlPhone
	Orders  OrdersPage
}
