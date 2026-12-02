package admin

// dutch translates the fixed texts of the page; a text without a translation stays English.
var dutch = map[string]string{
	"bridge": "bridge", "Sign out": "Uitloggen", "Set up": "Instellen", "Sign in": "Inloggen", "Save": "Bewaar", "Add": "Toevoegen", "Copy": "Kopieer", "Copied": "Gekopieerd", "Name": "Naam", "Revoke": "Intrekken",
	"Choose the password of this page. The setup code is in the log of the bridge:": "Kies het wachtwoord van deze pagina. De instelcode staat in het logboek van de bridge:",
	"Setup code": "Instelcode", "Password (at least 12 characters)": "Wachtwoord (minstens 12 tekens)", "Password again": "Wachtwoord nogmaals",
	"Admin password": "Beheerwachtwoord", "New password": "Nieuw wachtwoord", "Change password": "Wachtwoord wijzigen",
	"Changes are waiting for a restart.": "Wijzigingen wachten op een herstart.", "Restart the bridge": "Herstart de bridge",
	"A print is running. Wait until it is finished.": "Er loopt een print. Wacht tot die klaar is.",
	"Pair a device": "Toestel koppelen", "Pairing code": "Koppelcode", "Show the pairing code": "Toon de koppelcode",
	"Treat this code like a password. Anyone who has it can see the printer, camera, files and history.": "Behandel deze code als een wachtwoord. Wie hem heeft, kan de printer, camera, bestanden en geschiedenis zien.",
	"Paste the code in the app on the new device, then sign in with an account to control the printer.":  "Plak de code in de app op het nieuwe toestel en log daarna in met een account om de printer te besturen.",
	"Address and Cloudflare":            "Adres en Cloudflare",
	"Address of the bridge for the app": "Adres van de bridge voor de app",
	"A Cloudflare service token is stored. Leave the fields empty to keep it.": "Er is een Cloudflare-servicetoken opgeslagen. Laat de velden leeg om het te houden.",
	"Only needed when the address is behind Cloudflare Access.":                "Alleen nodig als het adres achter Cloudflare Access zit.",
	"Client ID": "Client-ID", "Client secret": "Client-geheim", "Remove the stored service token": "Verwijder het opgeslagen servicetoken",
	"Accounts": "Accounts", "An account signs in on the app to control the printer.": "Met een account log je in de app in om de printer te besturen.",
	"Sign out the devices of this account": "Log de toestellen van dit account uit", "No accounts yet.": "Nog geen accounts.", "Add an account": "Account toevoegen",
	"Devices": "Toestellen", "last seen": "laatst gezien", "No devices have signed in.": "Er is nog geen toestel ingelogd.",
	"Functions": "Functies", "Start prints": "Prints starten", "The app may start a print after a check and a confirmation.": "De app mag een print starten na een controle en een bevestiging.",
	"Slice on this server": "Slicen op deze server", "Needs the slicer container and the job directory, see the README.": "Vraagt de slicer-container en de opdrachtmap, zie de README.",
	"Calibration": "Kalibratie", "Not tested on a real printer. Moves the toolhead and the bed.": "Niet getest op een echte printer. Beweegt de printkop en het bed.",
	"Security": "Beveiliging", "Change the admin password": "Beheerwachtwoord wijzigen", "Replace the bridge token": "Bridge-token vervangen", "Replace and restart": "Vervang en herstart",
	"Use this when a pairing code has leaked. Every device, also yours, must pair again. The bridge restarts. Replace the Cloudflare service token at Cloudflare too; it is in the same code.": "Gebruik dit als een koppelcode is uitgelekt. Elk toestel, ook dat van jou, moet opnieuw koppelen. De bridge herstart. Vervang ook het servicetoken bij Cloudflare; dat zit in dezelfde code.",
	"The printer itself is set up in the app: Settings, Printer connection.": "De printer zelf stel je in de app in: Instellingen, Printerverbinding.",

	"The setup code is wrong. It is in the log of the bridge.":                                  "De instelcode klopt niet. Hij staat in het logboek van de bridge.",
	"The two passwords differ.":                                                                 "De twee wachtwoorden verschillen.",
	"The admin password is wrong.":                                                              "Het beheerwachtwoord klopt niet.",
	"Too many attempts. Wait a while and try again.":                                            "Te veel pogingen. Wacht even en probeer het opnieuw.",
	"Choose a password of at least 12 characters that differs from the name.":                   "Kies een wachtwoord van minstens 12 tekens dat verschilt van de naam.",
	"This name already exists.":                                                                 "Deze naam bestaat al.",
	"This no longer exists.":                                                                    "Dit bestaat niet meer.",
	"That did not work. See the log of the bridge.":                                             "Dat is niet gelukt. Zie het logboek van de bridge.",
	"The device list could not be read.":                                                        "De lijst met toestellen kon niet worden gelezen.",
	"A name has 3 to 32 characters: a-z, 0-9, dot, dash or underscore.":                         "Een naam heeft 3 tot 32 tekens: a-z, 0-9, punt, streepje of liggend streepje.",
	"Give the address as https://name, or http:// for an address on your home network.":         "Geef het adres als https://naam, of http:// voor een adres op je thuisnetwerk.",
	"Fill in both parts of the Cloudflare service token, or neither.":                           "Vul beide delen van het Cloudflare-servicetoken in, of geen van beide.",
	"Save the address of the bridge first.":                                                     "Bewaar eerst het adres van de bridge.",
	"The token comes from BRIDGE_TOKEN and cannot be replaced here.":                            "Het token komt uit BRIDGE_TOKEN en kan hier niet worden vervangen.",
	"Replacing the token failed. It may have changed already; check after the next restart.":    "Het token vervangen is mislukt. Het kan al wel gewijzigd zijn; controleer dat na de volgende herstart.",
	"The account was added.":                                                                    "Het account is toegevoegd.",
	"The password was changed.":                                                                 "Het wachtwoord is gewijzigd.",
	"The device was revoked.":                                                                   "Het toestel is ingetrokken.",
	"The pairing details were saved.":                                                           "De koppelgegevens zijn bewaard.",
	"Saved. Restart the bridge to apply it.":                                                    "Bewaard. Herstart de bridge om het toe te passen.",
	"The bridge is restarting. Reload this page in a moment.":                                   "De bridge herstart. Ververs deze pagina zo.",
	"The bridge token was replaced and the bridge is restarting. Every device must pair again.": "Het bridge-token is vervangen en de bridge herstart. Elk toestel moet opnieuw koppelen.",
}

func translate(lang, key string) string {
	if lang == "nl" {
		if v, ok := dutch[key]; ok {
			return v
		}
	}
	return key
}
