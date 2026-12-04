package store

import "testing"

// The deployment gives a URL without a password and sets PGPASSWORD.
func TestPasswordComesFromPGPASSWORD(t *testing.T) {
	t.Setenv("PGPASSWORD", "from-the-environment")

	config, err := connConfig("postgres://install_pings@db.acme.com:5432/install_pings?sslmode=require")
	if err != nil {
		t.Fatalf("connConfig: %v", err)
	}

	if config.Password != "from-the-environment" || config.User != "install_pings" || config.Database != "install_pings" {
		t.Errorf("user %q, database %q, password from PGPASSWORD: %t",
			config.User, config.Database, config.Password == "from-the-environment")
	}

	// A password in the URL wins, as with libpq.
	config, err = connConfig("postgres://install_pings:0123456789abcdef@db.acme.com:5432/install_pings")
	if err != nil {
		t.Fatalf("connConfig: %v", err)
	}

	if config.Password != "0123456789abcdef" {
		t.Error("the URL's password was not used")
	}
}
