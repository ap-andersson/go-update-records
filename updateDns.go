package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/glesys/glesys-go/v8"
	"github.com/spf13/viper"
)

const (
	publicIpUrl = "https://api.ipify.org"
	// Applies to each request separately, so one slow call does not affect the others.
	requestTimeout = 10 * time.Second
)

// DomainHosts is a domain and the hosts in it that should be kept up to date.
type DomainHosts struct {
	Domain string
	Hosts  []string
}

type Configurations struct {
	GLESYS_USERNAME       string
	GLESYS_APIKEY         string
	GLESYS_USE_PUBLIC_IP  bool
	GLESYS_IP_STARTS_WITH string
	GLESYS_TTL            int
	GLESYS_INTERVAL       int
	GLESYS_DOMAINS        string
	GLESYS_VERBOSE        bool
}

var verboseLogging bool

func main() {
	log(false, "Starting go-update-records... Woohoo!")

	configuration, err := loadConfiguration()
	if err != nil {
		log(false, "%s", err)
		os.Exit(1)
	}
	verboseLogging = configuration.GLESYS_VERBOSE

	domains, err := validateConfiguration(configuration)
	if err != nil {
		log(false, "Invalid configuration: %s", err)
		os.Exit(1)
	}

	// Cancelled on Ctrl+C and "docker stop", which aborts both waiting and ongoing requests.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	client := glesys.NewClient(configuration.GLESYS_USERNAME, configuration.GLESYS_APIKEY, "go-update-records")
	interval := time.Duration(configuration.GLESYS_INTERVAL) * time.Second

	for {
		runOnce(ctx, client, configuration, domains)

		select {
		case <-ctx.Done():
			log(false, "Shutting down")
			return
		case <-time.After(interval):
		}
	}
}

func loadConfiguration() (Configurations, error) {
	var configuration Configurations

	viper.AddConfigPath(".")
	viper.SetConfigName("config")
	viper.SetConfigType("yml")
	viper.AutomaticEnv()

	if err := viper.ReadInConfig(); err != nil {
		return configuration, fmt.Errorf("error reading config file: %w", err)
	}
	if err := viper.Unmarshal(&configuration); err != nil {
		return configuration, fmt.Errorf("unable to decode config: %w", err)
	}
	return configuration, nil
}

// validateConfiguration reports all problems at once and returns the parsed domains.
func validateConfiguration(configuration Configurations) ([]DomainHosts, error) {
	var problems []error

	if configuration.GLESYS_USERNAME == "" {
		problems = append(problems, errors.New("GLESYS_USERNAME is required"))
	}
	if configuration.GLESYS_APIKEY == "" {
		problems = append(problems, errors.New("GLESYS_APIKEY is required"))
	}
	if configuration.GLESYS_INTERVAL <= 0 {
		problems = append(problems, errors.New("GLESYS_INTERVAL must be greater than 0"))
	}
	// An empty prefix would match any address, usually 127.0.0.1.
	if !configuration.GLESYS_USE_PUBLIC_IP && configuration.GLESYS_IP_STARTS_WITH == "" {
		problems = append(problems, errors.New("GLESYS_IP_STARTS_WITH is required when GLESYS_USE_PUBLIC_IP is false"))
	}
	domains, err := parseDomains(configuration.GLESYS_DOMAINS)
	if err != nil {
		problems = append(problems, err)
	}

	return domains, errors.Join(problems...)
}

// parseDomains parses "<domain1>#<host1>,<host2>|<domain2>#<host1>".
func parseDomains(value string) ([]DomainHosts, error) {
	if strings.TrimSpace(value) == "" {
		return nil, errors.New("GLESYS_DOMAINS is required")
	}

	var result []DomainHosts
	for _, entry := range strings.Split(value, "|") {
		domain, hostList, found := strings.Cut(entry, "#")
		domain = strings.TrimSpace(domain)
		if !found || domain == "" {
			return nil, fmt.Errorf("GLESYS_DOMAINS has an invalid entry %q, expected <domain>#<host1>,<host2>", entry)
		}

		var hosts []string
		for _, host := range strings.Split(hostList, ",") {
			host = strings.TrimSpace(host)
			if host == "" || strings.Contains(host, "#") {
				return nil, fmt.Errorf("GLESYS_DOMAINS has an empty or invalid host in entry %q", entry)
			}
			hosts = append(hosts, host)
		}
		result = append(result, DomainHosts{Domain: domain, Hosts: hosts})
	}
	return result, nil
}

func runOnce(ctx context.Context, client *glesys.Client, configuration Configurations, domains []DomainHosts) {
	log(true, "Starting run")

	ipAddress, err := getRelevantIpAddress(ctx, configuration)
	if err != nil {
		if ctx.Err() == nil {
			log(false, "Failed to get relevant IP, skipping run. Reason: %s", err)
		}
		return
	}
	log(true, "Using IP: %s", ipAddress)

	var skippedRecords []string
	for _, domain := range domains {
		skippedRecords = append(skippedRecords, updateDomain(ctx, client, domain, ipAddress, configuration.GLESYS_TTL)...)
		if ctx.Err() != nil {
			return
		}
	}

	if len(skippedRecords) > 0 {
		log(false, "Did not need to update: %s", strings.Join(skippedRecords, ", "))
	}
	log(true, "Finishing run")
}

// updateDomain updates the A records of the hosts and returns those that were already correct.
func updateDomain(ctx context.Context, client *glesys.Client, domain DomainHosts, ipAddress net.IP, ttl int) []string {
	var skippedRecords []string

	listCtx, cancel := context.WithTimeout(ctx, requestTimeout)
	currentRecords, err := client.DNSDomains.ListRecords(listCtx, domain.Domain)
	cancel()
	if err != nil {
		if ctx.Err() == nil {
			log(false, "Failed to fetch current records for domain %s. Skipping. Error: %s", domain.Domain, err)
		}
		return nil
	}

	log(true, "Printing all A records for domain %s", domain.Domain)
	for _, r := range *currentRecords {
		if strings.EqualFold(r.Type, "A") {
			log(true, "    %s", formatRecord(r))
		}
	}

	for _, host := range domain.Hosts {
		selectedRecords := findARecords(*currentRecords, host)
		if len(selectedRecords) == 0 {
			log(false, "Unable to find an A record for host %s in domain %s, skipping", host, domain.Domain)
			continue
		}
		if len(selectedRecords) > 1 {
			log(true, "Found %d A records for host %s, updating all of them", len(selectedRecords), host)
		}

		for _, selectedRecord := range selectedRecords {
			if selectedRecord.Data == ipAddress.String() {
				log(true, "Already correct: %s", formatRecord(selectedRecord))
				skippedRecord := fmt.Sprintf("%s.%s", host, domain.Domain)
				if len(selectedRecords) > 1 {
					skippedRecord = fmt.Sprintf("%s (%d)", skippedRecord, selectedRecord.RecordID)
				}
				skippedRecords = append(skippedRecords, skippedRecord)
				continue
			}

			log(false, "Updating selected record: %s", formatRecord(selectedRecord))

			params := glesys.UpdateRecordParams{
				RecordID: selectedRecord.RecordID,
				Host:     selectedRecord.Host,
				Data:     ipAddress.String(),
				TTL:      selectedRecord.TTL,
			}
			if ttl > 0 {
				params.TTL = ttl
			}

			updateCtx, cancel := context.WithTimeout(ctx, requestTimeout)
			updatedRecord, err := client.DNSDomains.UpdateRecord(updateCtx, params)
			cancel()
			if err != nil {
				if ctx.Err() != nil {
					return skippedRecords
				}
				log(false, "Failed to update record: %s", err)
				continue
			}
			log(false, "Returned record: %s", formatRecord(*updatedRecord))
		}
	}
	return skippedRecords
}

// findARecords only returns A records, since the same host can also have MX, TXT and other records.
func findARecords(records []glesys.DNSDomainRecord, host string) []glesys.DNSDomainRecord {
	var result []glesys.DNSDomainRecord
	for _, r := range records {
		if strings.EqualFold(r.Type, "A") && strings.EqualFold(r.Host, host) {
			result = append(result, r)
		}
	}
	return result
}

func formatRecord(r glesys.DNSDomainRecord) string {
	return fmt.Sprintf("%d-%s.%s:%s (%d)", r.RecordID, r.Host, r.DomainName, r.Data, r.TTL)
}

func log(verboseOnly bool, format string, a ...any) {
	if !verboseOnly || verboseLogging {
		fmt.Printf("[%s] %s\n", time.Now().Format(time.DateTime), fmt.Sprintf(format, a...))
	}
}

func getRelevantIpAddress(ctx context.Context, configuration Configurations) (net.IP, error) {
	if configuration.GLESYS_USE_PUBLIC_IP {
		return getPublicIp(ctx, publicIpUrl)
	}
	return getLocalIp(configuration.GLESYS_IP_STARTS_WITH)
}

func getPublicIp(ctx context.Context, url string) (net.IP, error) {
	log(true, "Finding public IP...")

	ctx, cancel := context.WithTimeout(ctx, requestTimeout)
	defer cancel()

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, fmt.Errorf("error while creating public IP request: %w", err)
	}
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("error while fetching the public IP: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status when fetching the public IP: %s", response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, 1024))
	if err != nil {
		return nil, fmt.Errorf("error while reading the public IP: %w", err)
	}

	ipAddress := net.ParseIP(strings.TrimSpace(string(body))).To4()
	if ipAddress == nil {
		return nil, fmt.Errorf("public IP is not a valid IPv4 address: %q", body)
	}
	return ipAddress, nil
}

func getLocalIp(prefix string) (net.IP, error) {
	interfaces, err := net.Interfaces()
	if err != nil {
		return nil, fmt.Errorf("error while fetching interfaces: %w", err)
	}

	for _, currInterface := range interfaces {
		log(true, "  Current interface: %s", currInterface.Name)
		addresses, err := currInterface.Addrs()
		if err != nil {
			log(false, "Error while fetching addresses for interface: %s", err)
			continue
		}
		for _, address := range addresses {
			log(true, "    Current address: %s", address)
			ipNet, ok := address.(*net.IPNet)
			if !ok {
				continue
			}
			ipAddress := ipNet.IP.To4()
			if ipAddress != nil && strings.HasPrefix(ipAddress.String(), prefix) {
				return ipAddress, nil
			}
		}
	}
	return nil, fmt.Errorf("no local IP found that starts with: %s", prefix)
}
